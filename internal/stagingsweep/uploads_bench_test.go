package stagingsweep

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/s3"
)

// liveBucket is the S3-compatible bucket from KURRA_TEST_S3_*, as a kurra store
// and as a raw client that can start uploads and see them.
type liveBucket struct {
	store  *s3.Store
	client *awss3.Client
	bucket string
}

func newLiveBucket(tb testing.TB) liveBucket {
	tb.Helper()
	endpoint := os.Getenv("KURRA_TEST_S3_ENDPOINT")
	if endpoint == "" {
		tb.Skip("KURRA_TEST_S3_ENDPOINT not set")
	}
	cfg := s3.Config{
		Bucket:          os.Getenv("KURRA_TEST_S3_BUCKET"),
		Region:          os.Getenv("KURRA_TEST_S3_REGION"),
		Endpoint:        endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY"),
	}
	store, err := s3.New(context.Background(), cfg)
	if err != nil {
		tb.Fatal(err)
	}
	client := awss3.New(awss3.Options{
		Region:       cfg.Region,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		UsePathStyle: true,
		BaseEndpoint: aws.String(endpoint),
	})
	return liveBucket{store: store, client: client, bucket: cfg.Bucket}
}

// start opens a multipart upload at key with one small part and never
// completes it, as a process killed midway through a write does.
func (l liveBucket) start(tb testing.TB, key string) string {
	tb.Helper()
	ctx := context.Background()
	out, err := l.client.CreateMultipartUpload(ctx, &awss3.CreateMultipartUploadInput{Bucket: aws.String(l.bucket), Key: aws.String(key)})
	if err != nil {
		tb.Fatalf("CreateMultipartUpload: %v", err)
	}
	if _, err := l.client.UploadPart(ctx, &awss3.UploadPartInput{
		Bucket: aws.String(l.bucket), Key: aws.String(key), UploadId: out.UploadId,
		PartNumber: aws.Int32(1), Body: strings.NewReader(strings.Repeat("x", 1024)),
	}); err != nil {
		tb.Fatalf("UploadPart: %v", err)
	}
	return aws.ToString(out.UploadId)
}

// open lists the multipart uploads still open under prefix.
func (l liveBucket) open(tb testing.TB, prefix string) []string {
	tb.Helper()
	var keys []string
	in := &awss3.ListMultipartUploadsInput{Bucket: aws.String(l.bucket), Prefix: aws.String(prefix)}
	for {
		out, err := l.client.ListMultipartUploads(context.Background(), in)
		if err != nil {
			tb.Fatalf("ListMultipartUploads: %v", err)
		}
		for _, u := range out.Uploads {
			keys = append(keys, aws.ToString(u.Key))
		}
		if !aws.ToBool(out.IsTruncated) {
			return keys
		}
		in.KeyMarker, in.UploadIdMarker = out.NextKeyMarker, out.NextUploadIdMarker
	}
}

// abortAll aborts every upload under prefix, to clean up after a run.
func (l liveBucket) abortAll(prefix string) {
	ctx := context.Background()
	in := &awss3.ListMultipartUploadsInput{Bucket: aws.String(l.bucket), Prefix: aws.String(prefix)}
	for {
		out, err := l.client.ListMultipartUploads(ctx, in)
		if err != nil {
			return
		}
		for _, u := range out.Uploads {
			_, _ = l.client.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{Bucket: aws.String(l.bucket), Key: u.Key, UploadId: u.UploadId})
		}
		if !aws.ToBool(out.IsTruncated) {
			return
		}
		in.KeyMarker, in.UploadIdMarker = out.NextKeyMarker, out.NextUploadIdMarker
	}
}

// liveFixture is one tenant with one registry on the live bucket, under ids no
// other run uses.
func liveFixture(tb testing.TB) (*Job, liveBucket, string, string) {
	tb.Helper()
	l := newLiveBucket(tb)
	tenant := fmt.Sprintf("sweeptest-%d", time.Now().UnixNano())
	reg := tenant + "-reg"
	tb.Cleanup(func() {
		l.abortAll(tenant + "/")
		l.abortAll(registries.StoragePrefix(reg))
	})
	return &Job{
		Tenants:    fakeTenants{tenant},
		Registries: fakeRegistries{tenant: {{ID: reg}}},
		Stores:     fakeStores{tenant: l.store},
	}, l, tenant, reg
}

// everythingOld is a clock far enough ahead that every upload and staged file
// is past any age bound.
func everythingOld() time.Time { return time.Now().Add(100 * 24 * time.Hour) }

// BenchmarkSweep_IncompleteUpload leaves one multipart upload open under a
// registry's staging prefix, as a pod killed during a cold fill does, then
// runs the sweep with a clock that makes it old. uploads-aborted/op is how
// many of them the sweep closed and uploads-open/op how many it left; ns/op
// is the sweep pass alone.
//
// Needs KURRA_TEST_S3_* (make dev-deps):
//
//	make bench PKG=./internal/stagingsweep BENCH=BenchmarkSweep_IncompleteUpload
func BenchmarkSweep_IncompleteUpload(b *testing.B) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	job, l, _, reg := liveFixture(b)
	job.Now = everythingOld
	prefix := registries.StoragePrefix(reg)
	ctx := context.Background()
	var aborted, open loadtest.Counter

	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		l.start(b, fmt.Sprintf("%s.pending/%08x/npm/x/pkg-1.0.%d.tgz", prefix, i, i))
		before := len(l.open(b, prefix))
		b.StartTimer()

		if _, err := job.AbortUploads(ctx); err != nil {
			b.Fatal(err)
		}

		b.StopTimer()
		after := len(l.open(b, prefix))
		aborted.Add(int64(before - after))
		open.Add(int64(after))
		l.abortAll(prefix)
		b.StartTimer()
	}
	aborted.ReportPerOp(b, "uploads-aborted/op")
	open.ReportPerOp(b, "uploads-open/op")
}
