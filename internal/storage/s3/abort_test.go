package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
)

// stallAfter sends n bytes, then cancels the upload's context and fails, as a
// request body does when its read deadline passes.
type stallAfter struct {
	n      int64
	cancel context.CancelFunc
}

var errStalled = errors.New("body stalled")

func (r *stallAfter) Read(p []byte) (int, error) {
	if r.n == 0 {
		r.cancel()
		return 0, errStalled
	}
	n := int(min(int64(len(p)), r.n))
	clear(p[:n])
	r.n -= int64(n)
	return n, nil
}

// multipartFake accepts a multipart upload and records how it was aborted.
type multipartFake struct {
	manager.UploadAPIClient
	mu       sync.Mutex
	aborted  bool
	abortErr error // the abort context's error when it was sent
}

func (f *multipartFake) CreateMultipartUpload(context.Context, *awss3.CreateMultipartUploadInput, ...func(*awss3.Options)) (*awss3.CreateMultipartUploadOutput, error) {
	return &awss3.CreateMultipartUploadOutput{UploadId: aws.String("upload-1")}, nil
}

func (f *multipartFake) UploadPart(_ context.Context, in *awss3.UploadPartInput, _ ...func(*awss3.Options)) (*awss3.UploadPartOutput, error) {
	_, _ = io.Copy(io.Discard, in.Body)
	return &awss3.UploadPartOutput{ETag: aws.String("etag")}, nil
}

func (f *multipartFake) AbortMultipartUpload(ctx context.Context, _ *awss3.AbortMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.AbortMultipartUploadOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aborted, f.abortErr = true, ctx.Err()
	return &awss3.AbortMultipartUploadOutput{}, nil
}

// A multipart upload whose body fails after its context was cancelled is
// still aborted, on a context that is not.
func TestPut_StalledMultipartIsAbortedDespiteTheCancelledContext(t *testing.T) {
	fake := &multipartFake{}
	s := &Store{uploader: manager.NewUploader(abortDetached{fake}), bucket: "b"} //nolint:staticcheck // as New builds it
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := s.Put(ctx, "k", &stallAfter{n: manager.DefaultUploadPartSize + 1, cancel: cancel})
	if !errors.Is(err, errStalled) {
		t.Fatalf("Put = %v, want the body's error", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.aborted || fake.abortErr != nil {
		t.Fatalf("aborted = %v with context error %v, want an abort on a live context", fake.aborted, fake.abortErr)
	}
}

// The same against a real S3-compatible store: nothing of the upload is left.
func TestPut_StalledMultipartLeavesNoUpload(t *testing.T) {
	s := liveStore(t)
	key := fmt.Sprintf("%s/%d", t.Name(), time.Now().UnixNano())
	t.Cleanup(func() { abortUploads(s, t.Name()) })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The part in flight may fail on the cancelled context first.
	if _, err := s.Put(ctx, key, &stallAfter{n: manager.DefaultUploadPartSize + 1<<20, cancel: cancel}); err == nil {
		t.Fatal("Put of a stalled body succeeded")
	}
	out, err := s.client.ListMultipartUploads(t.Context(), &awss3.ListMultipartUploadsInput{Bucket: aws.String(s.bucket), Prefix: aws.String(key)})
	if err != nil {
		t.Fatalf("ListMultipartUploads: %v", err)
	}
	if len(out.Uploads) != 0 {
		t.Fatalf("%d multipart uploads left for %s", len(out.Uploads), key)
	}
	if ok, _ := s.Exists(t.Context(), key); ok {
		t.Fatal("the object exists after a failed upload")
	}
}

// abortUploads aborts the multipart uploads under prefix that a failed run
// left behind.
func abortUploads(s *Store, prefix string) {
	ctx := context.Background()
	out, err := s.client.ListMultipartUploads(ctx, &awss3.ListMultipartUploadsInput{Bucket: aws.String(s.bucket), Prefix: aws.String(prefix)})
	if err != nil {
		return
	}
	for _, u := range out.Uploads {
		_, _ = s.client.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{Bucket: aws.String(s.bucket), Key: u.Key, UploadId: u.UploadId})
	}
}
