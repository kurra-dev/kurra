package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// These tests run against a real AWS bucket and are opt-in: they skip unless
// KURRA_TEST_AWS_BUCKET and KURRA_TEST_AWS_REGION are set (see the
// test-aws-s3 make target). Credentials come from the AWS default chain.
//
//	KURRA_TEST_AWS_BUCKET, KURRA_TEST_AWS_REGION  bucket under test
//	KURRA_TEST_AWS_ROLE_ARN, KURRA_TEST_AWS_EXTERNAL_ID
//	                                              also run the suite through
//	                                              an assumed role
//	KURRA_TEST_AWS_KMS_KEY_ID                     the bucket encrypts with this
//	                                              SSE-KMS key by default
//	KURRA_TEST_AWS_SOURCE_IP_CONDITION=1          the bucket policy allows only
//	                                              this machine's address
//
// Every object is written under a per-run prefix and removed afterwards.

func awsBucket(t *testing.T) (bucket, region string) {
	t.Helper()
	bucket, region = os.Getenv("KURRA_TEST_AWS_BUCKET"), os.Getenv("KURRA_TEST_AWS_REGION")
	if bucket == "" || region == "" {
		t.Skip("KURRA_TEST_AWS_BUCKET and KURRA_TEST_AWS_REGION not set: the AWS S3 tests are opt-in")
	}
	return bucket, region
}

// awsStores are the stores the AWS tests run against: the default credential
// chain, and an assumed role when KURRA_TEST_AWS_ROLE_ARN is set.
func awsStores(t *testing.T) map[string]func(*testing.T) storage.Store {
	t.Helper()
	bucket, region := awsBucket(t)
	public := "https://s3." + region + ".amazonaws.com"
	stores := map[string]func(*testing.T) storage.Store{
		"default credential chain": func(t *testing.T) storage.Store {
			s, err := New(context.Background(), Config{Bucket: bucket, Region: region, PublicEndpoint: public})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			return s
		},
	}
	if roleARN := os.Getenv("KURRA_TEST_AWS_ROLE_ARN"); roleARN != "" {
		stores["assumed role"] = func(t *testing.T) storage.Store {
			cfg, err := awsconfig.LoadDefaultConfig(context.Background(), awsconfig.WithRegion(region))
			if err != nil {
				t.Fatalf("load AWS config: %v", err)
			}
			return NewAssumeRole(AssumeRoleConfig{
				Bucket: bucket, Region: region, PublicEndpoint: public,
				RoleARN: roleARN, ExternalID: os.Getenv("KURRA_TEST_AWS_EXTERNAL_ID"),
				STSClient: sts.NewFromConfig(cfg),
			})
		}
	}
	return stores
}

func TestConformance_AWS(t *testing.T) {
	for name, newStore := range awsStores(t) {
		t.Run(name, func(t *testing.T) {
			storagetest.RunConformance(t, storagetest.Backend{
				Name:     "aws s3 (" + name + ")",
				NewStore: newStore,
				HTTPClient: &http.Client{
					Timeout:       30 * time.Second,
					CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
				},
				Caps: storagetest.Capabilities{
					ServesURLs:         true,
					ContentTypeFromKey: true,
					ResponseOverrides:  true,
					Range:              true,
					HeadRejected:       true,
					Expiry:             true,
					HostBinding:        true,
					// Buckets are addressed by the Host header
					// (<bucket>.s3.<region>.amazonaws.com), so another Host
					// is refused as an unknown bucket or host rather than as
					// a signature mismatch.
					HostMismatchIsSignatureError: false,
				},
			})
		})
	}
}

// A bucket whose default encryption is SSE-KMS stores what kurra writes
// encrypted, and still serves it through a presigned URL (SigV4 is what makes
// that work: SigV2 URLs cannot read KMS-encrypted objects).
func TestAWS_SSEKMSBucket(t *testing.T) {
	keyID := os.Getenv("KURRA_TEST_AWS_KMS_KEY_ID")
	if keyID == "" {
		t.Skip("KURRA_TEST_AWS_KMS_KEY_ID not set")
	}
	bucket, region := awsBucket(t)
	for name, newStore := range awsStores(t) {
		t.Run(name, func(t *testing.T) {
			s := newStore(t).(*Store)
			ctx := context.Background()
			key := "kurra-conformance/kms-" + time.Now().Format("20060102-150405.000") + "/object.bin"
			data := bytes.Repeat([]byte("kms"), 1000)
			if _, err := s.Put(ctx, key, bytes.NewReader(data)); err != nil {
				t.Fatalf("Put: %v", err)
			}
			t.Cleanup(func() { _ = s.Delete(context.Background(), key) })

			head, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
			if err != nil {
				t.Fatalf("HeadObject (%s): %v", region, err)
			}
			if got := string(head.ServerSideEncryption); got != "aws:kms" {
				t.Fatalf("ServerSideEncryption = %q, want aws:kms", got)
			}
			if !strings.HasPrefix(keyID, "alias/") && !strings.Contains(aws.ToString(head.SSEKMSKeyId), keyID[strings.LastIndex(keyID, "/")+1:]) {
				t.Fatalf("SSEKMSKeyId = %q, want it to name %q", aws.ToString(head.SSEKMSKeyId), keyID)
			}

			p, err := s.PresignGet(ctx, key, storage.PresignOptions{TTL: time.Minute})
			if err != nil {
				t.Fatalf("PresignGet: %v", err)
			}
			resp, err := http.Get(p.URL) //nolint:gosec // the URL is this test's own PresignGet output
			if err != nil {
				t.Fatalf("GET presigned URL: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || sha256.Sum256(body) != sha256.Sum256(data) {
				t.Fatalf("GET of a KMS-encrypted object through a presigned URL = HTTP %d (%d bytes), want 200 with the object", resp.StatusCode, len(body))
			}
		})
	}
}

// For a bucket whose policy allows only certain source addresses
// (aws:SourceIp): a URL fetched from an allowed address works. This does not
// test the refusal from other addresses, which needs a second network.
func TestAWS_SourceIPCondition_AllowedAddressCanUsePresignedURL(t *testing.T) {
	if os.Getenv("KURRA_TEST_AWS_SOURCE_IP_CONDITION") != "1" {
		t.Skip("KURRA_TEST_AWS_SOURCE_IP_CONDITION=1 not set")
	}
	awsBucket(t)
	for name, newStore := range awsStores(t) {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			ctx := context.Background()
			key := "kurra-conformance/sourceip-" + time.Now().Format("20060102-150405.000") + "/object.bin"
			if _, err := s.Put(ctx, key, strings.NewReader("allowed")); err != nil {
				t.Fatalf("Put from the allowed address: %v", err)
			}
			t.Cleanup(func() { _ = s.Delete(context.Background(), key) })

			p, err := s.(storage.Presigner).PresignGet(ctx, key, storage.PresignOptions{TTL: time.Minute})
			if err != nil {
				t.Fatalf("PresignGet: %v", err)
			}
			resp, err := http.Get(p.URL) //nolint:gosec // the URL is this test's own PresignGet output
			if err != nil {
				t.Fatalf("GET presigned URL: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || string(body) != "allowed" {
				t.Fatalf("GET from the allowed address = HTTP %d %q, want 200 \"allowed\"", resp.StatusCode, body)
			}
		})
	}
}
