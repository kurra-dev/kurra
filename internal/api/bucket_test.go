package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeBucketStore is a real (not dumb) fake of bucket.Store — only
// GetBucket/ResolveBucket are exercised by bucketTestConnectionHandler's
// tests.
type fakeBucketStore struct {
	byTenant map[string]bucket.Bucket
}

func (f *fakeBucketStore) SetBucket(ctx context.Context, tenantID string, params bucket.SetBucketParams) (bucket.Bucket, error) {
	return bucket.Bucket{}, nil
}
func (f *fakeBucketStore) GetBucket(ctx context.Context, tenantID string) (bucket.Bucket, error) {
	b, ok := f.byTenant[tenantID]
	if !ok {
		return bucket.Bucket{}, bucket.ErrNotFound
	}
	return b, nil
}
func (f *fakeBucketStore) ResolveBucket(ctx context.Context, tenantID string) (bucket.ResolvedBucket, error) {
	b, err := f.GetBucket(ctx, tenantID)
	if err != nil {
		return bucket.ResolvedBucket{}, err
	}
	return bucket.ResolvedBucket{Bucket: b}, nil
}
func (f *fakeBucketStore) DeleteBucket(ctx context.Context, tenantID string) error { return nil }

// fakeBucketTester is a real (not dumb) fake of bucket.Tester —
// configurable per test case via testErr.
type fakeBucketTester struct {
	testErr error
	tested  bucket.ResolvedBucket
}

func (f *fakeBucketTester) Test(ctx context.Context, b bucket.ResolvedBucket) error {
	f.tested = b
	return f.testErr
}

// TestGetDefaultStorageHandler covers the transparency gap fixed
// alongside this: nothing surfaced the deployment's own default blob
// store to the console before (only a startup log line), so an admin
// had no way to tell which bucket/endpoint cached artifacts were
// actually landing in.
func TestGetDefaultStorageHandler(t *testing.T) {
	newRequest := func(deps Deps) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/storage", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		getDefaultStorageHandler(deps)(c)
		return w
	}

	t.Run("reports S3-compatible storage with no secrets", func(t *testing.T) {
		deps := Deps{DefaultStorage: DefaultStorageInfo{
			Kind: "s3", Bucket: "kurra-dev", Endpoint: "http://host.docker.internal:9000", Region: "us-east-1",
		}}
		w := newRequest(deps)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got DefaultStorageInfo
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got != (DefaultStorageInfo{Kind: "s3", Bucket: "kurra-dev", Endpoint: "http://host.docker.internal:9000", Region: "us-east-1"}) {
			t.Fatalf("unexpected body: %+v", got)
		}
	})
}

// TestValidatePutBucketRequest_EndpointSSRF is the regression test for
// the bucket-endpoint SSRF finding: auth_mode "static"'s endpoint is a
// tenant-supplied outbound fetch target (bucketTestConnectionHandler
// actually dials it) and must be rejected the same way OCI's
// upstream_host/apt's upstream_base already are when it resolves to a
// loopback/link-local/private/metadata address.
func TestValidatePutBucketRequest_EndpointSSRF(t *testing.T) {
	base := putBucketRequest{
		Bucket: "b", Region: "us-east-1", AuthMode: bucket.AuthModeStatic,
		AccessKeyID: "a", SecretAccessKey: "s",
	}

	unsafe := []string{
		"http://127.0.0.1:9000",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5:9000",
		"http://localhost:9000",
	}
	for _, endpoint := range unsafe {
		req := base
		req.Endpoint = endpoint
		if details := validatePutBucketRequest(context.Background(), "", Deps{}, req); len(details) == 0 {
			t.Errorf("endpoint %q: want a validation error, got none", endpoint)
		}
	}

	safe := []string{
		"", // blank means real AWS
		"https://s3.amazonaws.com",
		"http://minio.example.com:9000",
	}
	for _, endpoint := range safe {
		req := base
		req.Endpoint = endpoint
		if details := validatePutBucketRequest(context.Background(), "", Deps{}, req); len(details) != 0 {
			t.Errorf("endpoint %q: want no validation error, got %+v", endpoint, details)
		}
	}
}

func TestBucketHandlers_RecordAudit(t *testing.T) {
	t.Run("set", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}, Audit: auditLogger}

		body, _ := json.Marshal(putBucketRequest{
			Bucket: "acme-cache", Region: "us-east-1", AuthMode: bucket.AuthModeStatic,
			AccessKeyID: "AKIA...", SecretAccessKey: "super-secret",
		})
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/bucket", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		putBucketHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		got := auditStore.events[0]
		if got.Actor != "admin-1" || got.Action != audit.ActionBucketSet || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=admin-1 action=%s tenant_id=t1", got, audit.ActionBucketSet)
		}
		if bytes.Contains([]byte(got.Detail), []byte("super-secret")) {
			t.Fatalf("event detail leaked the secret access key: %+v", got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1"}}}, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/bucket", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})

		deleteBucketHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionBucketDelete {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionBucketDelete)
		}
	})
}

// A publisher's role must not configure or remove the tenant bucket; an
// admin may.
func TestBucketWrite_DeniedToPublisherAllowedToAdmin(t *testing.T) {
	tokens := newFakeTokenStore()
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RolePublisher} {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: role, RoleID: string(role), UserID: "u-" + string(role)}
	}
	auditLogger, _ := newRecordingAudit()
	router := NewRouter(Deps{
		Tokens:             tokens,
		PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
		Buckets:            &fakeBucketStore{byTenant: map[string]bucket.Bucket{}},
		Audit:              auditLogger,

		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	})
	put, _ := json.Marshal(putBucketRequest{
		Bucket: "acme-cache", Region: "us-east-1", AuthMode: bucket.AuthModeStatic,
		AccessKeyID: "AKIA...", SecretAccessKey: "secret",
	})
	do := func(method, token string, body []byte) int {
		req := httptest.NewRequest(method, "/api/v1/tenants/t1/bucket", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := do(http.MethodPut, "tok-publisher", put); got != http.StatusForbidden {
		t.Errorf("publisher PUT: status %d, want 403", got)
	}
	if got := do(http.MethodDelete, "tok-publisher", nil); got != http.StatusForbidden {
		t.Errorf("publisher DELETE: status %d, want 403", got)
	}
	if got := do(http.MethodPut, "tok-admin", put); got != http.StatusOK {
		t.Errorf("admin PUT: status %d, want 200", got)
	}
	if got := do(http.MethodDelete, "tok-admin", nil); got != http.StatusNoContent {
		t.Errorf("admin DELETE: status %d, want 204", got)
	}
}

func TestBucketTestConnectionHandler(t *testing.T) {
	newRequest := func(deps Deps) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/bucket/test-connection", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})
		bucketTestConnectionHandler(deps)(c)
		return w
	}

	t.Run("no BucketTester configured: not found, not a fabricated result", func(t *testing.T) {
		store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1"}}}
		w := newRequest(Deps{Buckets: store})
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("no bucket configured yet: not found", func(t *testing.T) {
		w := newRequest(Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}, BucketTester: &fakeBucketTester{}})
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("a real, reachable bucket: ok:true", func(t *testing.T) {
		configured := bucket.Bucket{TenantID: "t1", Name: "acme-cache", Region: "us-west-2", RoleARN: "arn:aws:iam::1:role/r", ExternalID: "e1"}
		tester := &fakeBucketTester{}
		w := newRequest(Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": configured}}, BucketTester: tester})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got bucketTestConnectionResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !got.OK || got.Reason != "" {
			t.Fatalf("unexpected body: %+v", got)
		}
		// Tested the tenant's real, SAVED config — never anything
		// client-supplied (this request had no body at all).
		if tester.tested.Bucket != configured {
			t.Fatalf("Test called with %+v, want %+v", tester.tested.Bucket, configured)
		}
	})

	t.Run("a broken role/bucket: 200 with ok:false and the real reason, not an HTTP error", func(t *testing.T) {
		store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}}
		w := newRequest(Deps{Buckets: store, BucketTester: &fakeBucketTester{testErr: errors.New("AccessDenied: not authorized to perform sts:AssumeRole")}})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got bucketTestConnectionResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.OK || got.Reason == "" {
			t.Fatalf("unexpected body: %+v", got)
		}
	})
}
