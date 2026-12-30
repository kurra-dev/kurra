package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeBucketStore is a real (not dumb) fake of bucket.Store: SetBucket
// persists what it is given, so a PUT followed by a read sees it.
type fakeBucketStore struct {
	byTenant map[string]bucket.Bucket
	secrets  map[string]string
}

func (f *fakeBucketStore) SetBucket(ctx context.Context, tenantID string, params bucket.SetBucketParams) (bucket.Bucket, error) {
	if f.byTenant == nil {
		f.byTenant = map[string]bucket.Bucket{}
	}
	if f.secrets == nil {
		f.secrets = map[string]string{}
	}
	// Like the real store: an external ID on first set, in either mode, kept
	// across every update.
	externalID := f.byTenant[tenantID].ExternalID
	if externalID == "" {
		externalID = "kurra_ext_" + tenantID
	}
	b := bucket.Bucket{
		TenantID: tenantID, Name: params.Bucket, Region: params.Region, AuthMode: params.AuthMode,
		Endpoint: params.Endpoint, PublicEndpoint: params.PublicEndpoint, ForcePathStyle: params.ForcePathStyle,
		AllowPrivateEndpoint: params.AllowPrivateEndpoint, RoleARN: params.RoleARN, ExternalID: externalID,
		AccessKeyID: params.AccessKeyID, ServiceAccount: params.ServiceAccount,
	}
	f.byTenant[tenantID] = b
	f.secrets[tenantID] = params.SecretAccessKey
	return b, nil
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
	return bucket.ResolvedBucket{Bucket: b, SecretAccessKey: f.secrets[tenantID]}, nil
}
func (f *fakeBucketStore) DeleteBucket(ctx context.Context, tenantID string) error {
	if _, ok := f.byTenant[tenantID]; !ok {
		return bucket.ErrNotFound
	}
	delete(f.byTenant, tenantID)
	return nil
}
func (f *fakeBucketStore) BucketsNamed(ctx context.Context, name string) ([]bucket.Bucket, error) {
	var out []bucket.Bucket
	for _, b := range f.byTenant {
		if b.Name == name {
			out = append(out, b)
		}
	}
	return out, nil
}

// fakeBucketTester is a real (not dumb) fake of bucket.Tester —
// configurable per test case via result and markerErr.
type fakeBucketTester struct {
	result    bucket.TestResult
	markerErr error
	claimErr  error

	tested   bucket.ResolvedBucket
	verified []bucket.ResolvedBucket
	claimed  []bucket.ResolvedBucket
}

func (f *fakeBucketTester) Test(ctx context.Context, tenantID string, b bucket.ResolvedBucket) bucket.TestResult {
	f.tested = b
	return f.result
}

func (f *fakeBucketTester) VerifyClaim(ctx context.Context, tenantID string, b bucket.ResolvedBucket) error {
	f.claimed = append(f.claimed, b)
	return f.claimErr
}

func (f *fakeBucketTester) VerifyMarker(ctx context.Context, tenantID string, b bucket.ResolvedBucket) error {
	f.verified = append(f.verified, b)
	return f.markerErr
}

// fakeContentChecker answers whether a tenant has stored content.
type fakeContentChecker struct {
	has bool
	err error
}

func (f fakeContentChecker) HasAny(ctx context.Context, tenantID string) (bool, error) {
	return f.has, f.err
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
		"http://168.63.129.16/metadata/",
		"http://[fd00:ec2::254]/",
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
		if raw, _ := json.Marshal(got.Metadata); got.Detail != "" || bytes.Contains(raw, []byte("super-secret")) {
			t.Fatalf("event leaked the secret access key or carries a detail: %+v", got)
		}
		if got.Metadata["bucket"] == nil || got.Metadata["auth_mode"] == nil {
			t.Fatalf("event metadata = %v, want the bucket and auth mode", got.Metadata)
		}
	})

	t.Run("delete", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{
			Buckets:       &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1"}}},
			TenantContent: fakeContentChecker{},
			Audit:         auditLogger,
		}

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

type recordingBucketCache struct{ invalidated []string }

func (r *recordingBucketCache) Invalidate(tenantID string) {
	r.invalidated = append(r.invalidated, tenantID)
}

// Setting or deleting a bucket drops the request path's cached config for
// that tenant, so the next download uses the new config.
func TestBucketHandlers_InvalidateTheRequestPathCache(t *testing.T) {
	principal := auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin}
	t.Run("set", func(t *testing.T) {
		cache := &recordingBucketCache{}
		deps := Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}, BucketCache: cache}
		body, _ := json.Marshal(putBucketRequest{
			Bucket: "acme-cache", Region: "us-east-1", AuthMode: bucket.AuthModeStatic,
			AccessKeyID: "AKIA...", SecretAccessKey: "super-secret",
		})
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/bucket", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, principal)

		putBucketHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(cache.invalidated) != 1 || cache.invalidated[0] != "t1" {
			t.Fatalf("invalidated = %v, want [t1]", cache.invalidated)
		}
	})

	t.Run("delete", func(t *testing.T) {
		cache := &recordingBucketCache{}
		deps := Deps{
			Buckets:       &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1"}}},
			TenantContent: fakeContentChecker{},
			BucketCache:   cache,
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/bucket", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, principal)

		deleteBucketHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(cache.invalidated) != 1 || cache.invalidated[0] != "t1" {
			t.Fatalf("invalidated = %v, want [t1]", cache.invalidated)
		}
	})
}

// A publisher's role must not configure or remove the tenant bucket; an
// admin may.
func newBucketBodyRouter(t *testing.T) (http.Handler, *fakeBucketStore) {
	t.Helper()
	tokens := newFakeTokenStore()
	tokens.tokens["tok-admin"] = auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-admin"}
	auditLogger, _ := newRecordingAudit()
	store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}
	return NewRouter(Deps{
		Tokens:             tokens,
		PermissionResolver: NewPermissionResolver(rbactest.NewStore(), nil),
		Buckets:            store,
		TenantContent:      fakeContentChecker{},
		Audit:              auditLogger,

		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	}), store
}

func TestPutBucket_RefusesAnOversizedBody(t *testing.T) {
	router, store := newBucketBodyRouter(t)
	body := `{"bucket":"` + strings.Repeat("a", DefaultJSONBodyLimit) + `"}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/bucket", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer tok-admin")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %.200s)", rec.Code, rec.Body.String())
	}
	if len(store.byTenant) != 0 {
		t.Fatalf("a refused body stored a bucket")
	}
}

// A body that stalls is cut off by the read deadline through the full router.
func TestPutBucket_StalledBodyIsCutOff(t *testing.T) {
	setBodyReadTimeout(t, 300*time.Millisecond)
	router, _ := newBucketBodyRouter(t)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	stop := time.AfterFunc(5*time.Second, func() { _ = pw.CloseWithError(errors.New("no read deadline")) })
	t.Cleanup(func() { stop.Stop() })
	go func() { _, _ = pw.Write([]byte(`{"bucket":`)) }()
	req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/tenants/t1/bucket", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer tok-admin")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", resp.StatusCode)
	}
}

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
		TenantContent:      fakeContentChecker{},
		Audit:              auditLogger,
		AWSAssumerRoleARN:  "arn:aws:iam::999999999999:role/kurra",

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
	policies, _ := json.Marshal(assumeRolePoliciesRequest{RoleARN: "arn:aws:iam::123456789012:role/kurra-bucket"})
	doAt := func(method, path, token string, body []byte) int {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}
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
	const policiesPath = "/api/v1/tenants/t1/bucket/assume-role-policies"
	if got := doAt(http.MethodPost, policiesPath, "tok-publisher", policies); got != http.StatusForbidden {
		t.Errorf("publisher POST assume-role-policies: status %d, want 403", got)
	}
	if got := doAt(http.MethodPost, policiesPath, "tok-admin", policies); got != http.StatusOK {
		t.Errorf("admin POST assume-role-policies: status %d, want 200", got)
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

	t.Run("no bucket configured yet: 404 bucket_not_configured", func(t *testing.T) {
		w := newRequest(Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}, BucketTester: &fakeBucketTester{}})
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Error.Code != CodeBucketNotConfigured {
			t.Fatalf("body = %s, want error code %q", w.Body.String(), CodeBucketNotConfigured)
		}
	})

	t.Run("a real, reachable bucket: ok:true with the public-endpoint check", func(t *testing.T) {
		configured := bucket.Bucket{TenantID: "t1", Name: "acme-cache", Region: "us-west-2", RoleARN: "arn:aws:iam::1:role/r", ExternalID: "e1"}
		expires := time.Now().Add(15 * time.Minute).UTC()
		tester := &fakeBucketTester{result: bucket.TestResult{
			CanPresign: true,
			Public: bucket.PublicCheck{
				Status: bucket.PublicSigned, Host: "storage.example.net",
				ProbeURL: "https://storage.example.net/.kurra/tenant?X-Amz-Signature=abc", ProbeExpiresAt: expires,
			},
		}}
		w := newRequest(Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": configured}}, BucketTester: tester})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got bucketTestConnectionResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !got.OK || got.Reason != "" || !got.CanPresign {
			t.Fatalf("unexpected body: %+v", got)
		}
		pub := got.PublicEndpoint
		if pub.Status != bucket.PublicSigned || pub.Host != "storage.example.net" || pub.Message == "" ||
			pub.ProbeURL != tester.result.Public.ProbeURL || pub.ProbeExpiresAt == nil {
			t.Fatalf("public_endpoint = %+v, want the signed check with its probe", pub)
		}
		if !strings.HasPrefix(pub.CurlCommand, "curl ") || !strings.Contains(pub.CurlCommand, pub.ProbeURL) {
			t.Fatalf("curl_command = %q, want a curl of the probe URL", pub.CurlCommand)
		}
		// Tested the tenant's real, SAVED config — never anything
		// client-supplied (this request had no body at all).
		if tester.tested.Bucket != configured {
			t.Fatalf("Test called with %+v, want %+v", tester.tested.Bucket, configured)
		}
	})

	t.Run("a broken role/bucket: 200 with ok:false and the real reason, not an HTTP error", func(t *testing.T) {
		store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1", RoleARN: "arn:aws:iam::1:role/r"}}}
		failed := bucket.TestResult{
			EndpointErr: errors.New("AccessDenied: not authorized to perform sts:AssumeRole"),
			Public:      bucket.PublicCheck{Status: bucket.PublicNotChecked},
		}
		w := newRequest(Deps{Buckets: store, BucketTester: &fakeBucketTester{result: failed}})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got bucketTestConnectionResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.OK || got.Reason == "" || got.PublicEndpoint.Status != bucket.PublicNotChecked {
			t.Fatalf("unexpected body: %+v", got)
		}
	})
}

func bucketAdminRequest(handler gin.HandlerFunc, method string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/v1/tenants/t1/bucket", reader)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "admin-1", Role: tenancy.RoleAdmin})
	handler(c)
	return rec
}

func requireBucketError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, status, rec.Body.String())
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != code {
		t.Fatalf("body = %s, want error code %q", rec.Body.String(), code)
	}
}

func TestBucketHandlers_NoBucketIs404BucketNotConfigured(t *testing.T) {
	deps := Deps{Buckets: &fakeBucketStore{}, BucketTester: &fakeBucketTester{}, TenantContent: fakeContentChecker{}}

	rec := bucketAdminRequest(getBucketHandler(deps), http.MethodGet, nil)
	requireBucketError(t, rec, http.StatusNotFound, CodeBucketNotConfigured)
	if !strings.Contains(rec.Body.String(), BucketNotConfiguredMessage) {
		t.Fatalf("GET body = %s, want the shared message", rec.Body.String())
	}
	requireBucketError(t, bucketAdminRequest(deleteBucketHandler(deps), http.MethodDelete, nil), http.StatusNotFound, CodeBucketNotConfigured)
	requireBucketError(t, bucketAdminRequest(bucketTestConnectionHandler(deps), http.MethodPost, nil), http.StatusNotFound, CodeBucketNotConfigured)
}

func TestGetBucket_ReportsCanPresignAndHasContent(t *testing.T) {
	store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1", AuthMode: bucket.AuthModeStatic}}}
	cases := []struct {
		name        string
		resolver    cache.BucketResolver
		content     fakeContentChecker
		wantPresign bool
		wantContent bool
	}{
		{name: "presigning store, no content", resolver: storagetest.Shared{Store: storagetest.NewPresignStore()}, wantPresign: true},
		{name: "plain store, with content", resolver: storagetest.Shared{Store: memstore.New()}, content: fakeContentChecker{has: true}, wantContent: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := Deps{Buckets: store, TenantContent: tc.content, Gateway: cache.New(tc.resolver)}
			rec := bucketAdminRequest(getBucketHandler(deps), http.MethodGet, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var got bucketResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.CanPresign != tc.wantPresign || got.HasContent != tc.wantContent {
				t.Fatalf("can_presign = %v, has_content = %v, want %v and %v", got.CanPresign, got.HasContent, tc.wantPresign, tc.wantContent)
			}
		})
	}

	t.Run("no content checker counts as having content", func(t *testing.T) {
		rec := bucketAdminRequest(getBucketHandler(Deps{Buckets: store}), http.MethodGet, nil)
		var got bucketResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.HasContent {
			t.Fatalf("body = %s, want has_content true", rec.Body.String())
		}
	})
}

func TestPutBucket_RefusesABucketAnotherTenantUses(t *testing.T) {
	auditLogger, auditStore := newRecordingAudit()
	store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{
		"t2": {TenantID: "t2", Name: "shared", Region: "us-east-1", AuthMode: bucket.AuthModeStatic},
	}}
	deps := Deps{Buckets: store, TenantContent: fakeContentChecker{}, Audit: auditLogger}
	req := putBucketRequest{Bucket: "shared", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA", SecretAccessKey: "s"}

	requireBucketError(t, bucketAdminRequest(putBucketHandler(deps), http.MethodPut, req), http.StatusConflict, CodeConflict)
	if _, err := store.GetBucket(t.Context(), "t1"); !errors.Is(err, bucket.ErrNotFound) {
		t.Fatalf("a refused PUT stored a bucket for t1: %v", err)
	}
	if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionBucketRefused || auditStore.events[0].TenantID != "t1" {
		t.Fatalf("audit events = %+v, want one %s for t1", auditStore.events, audit.ActionBucketRefused)
	}

	// A bucket of the same name elsewhere is fine; a tenant may re-save its own.
	req.Bucket = "mine"
	if rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, req); rec.Code != http.StatusOK {
		t.Fatalf("PUT of an unused bucket: status = %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, req); rec.Code != http.StatusOK {
		t.Fatalf("re-saving the tenant's own bucket: status = %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestPutBucket_ChangesOnceTheTenantHasContent(t *testing.T) {
	existing := func() *fakeBucketStore {
		return &fakeBucketStore{
			byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA"}},
			secrets:  map[string]string{"t1": "s"},
		}
	}
	same := putBucketRequest{Bucket: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA", SecretAccessKey: "s"}
	with := func(mutate func(r *putBucketRequest)) putBucketRequest {
		r := same
		mutate(&r)
		return r
	}

	cases := []struct {
		name         string
		content      Deps // TenantContent only
		tester       *fakeBucketTester
		req          putBucketRequest
		wantStatus   int
		wantVerified int
	}{
		{"name change without content", Deps{TenantContent: fakeContentChecker{}}, &fakeBucketTester{}, with(func(r *putBucketRequest) { r.Bucket = "other" }), http.StatusOK, 0},
		{"name change with content", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{}, with(func(r *putBucketRequest) { r.Bucket = "other" }), http.StatusConflict, 0},
		{"name change with no content checker", Deps{}, &fakeBucketTester{}, with(func(r *putBucketRequest) { r.Bucket = "other" }), http.StatusConflict, 0},
		{"connection change without content skips the marker", Deps{TenantContent: fakeContentChecker{}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMismatch}, with(func(r *putBucketRequest) { r.Region = "eu-west-1" }), http.StatusOK, 0},
		{"connection change the marker confirms", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{}, with(func(r *putBucketRequest) { r.Region = "eu-west-1" }), http.StatusOK, 1},
		{"connection change to another tenant's bucket", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMismatch}, with(func(r *putBucketRequest) { r.Region = "eu-west-1" }), http.StatusConflict, 1},
		{"connection change to a bucket without a marker", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMissing}, with(func(r *putBucketRequest) { r.SecretAccessKey = "rotated" }), http.StatusConflict, 1},
		{"public endpoint change needs no marker", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMismatch}, with(func(r *putBucketRequest) { r.PublicEndpoint = "https://storage.example.net" }), http.StatusOK, 0},
		{"force path style change needs no marker", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMismatch}, with(func(r *putBucketRequest) { r.ForcePathStyle = true }), http.StatusOK, 0},
		{"no change at all", Deps{TenantContent: fakeContentChecker{has: true}}, &fakeBucketTester{markerErr: bucket.ErrMarkerMismatch}, same, http.StatusOK, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auditLogger, auditStore := newRecordingAudit()
			deps := tc.content
			deps.Buckets = existing()
			deps.BucketTester = tc.tester
			deps.Audit = auditLogger

			rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, tc.req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if len(tc.tester.verified) != tc.wantVerified {
				t.Fatalf("marker checks = %d, want %d", len(tc.tester.verified), tc.wantVerified)
			}
			wantAction := audit.ActionBucketSet
			if tc.wantStatus == http.StatusConflict {
				wantAction = audit.ActionBucketRefused
			}
			if len(auditStore.events) != 1 || auditStore.events[0].Action != wantAction {
				t.Fatalf("audit events = %+v, want exactly one %s", auditStore.events, wantAction)
			}
			stored, _ := deps.Buckets.GetBucket(t.Context(), "t1")
			if tc.wantStatus == http.StatusConflict && (stored.Name != "acme" || stored.Region != "us-east-1") {
				t.Fatalf("a refused PUT changed the stored bucket: %+v", stored)
			}
		})
	}

	t.Run("a connection change with no tester is refused", func(t *testing.T) {
		deps := Deps{Buckets: existing(), TenantContent: fakeContentChecker{has: true}}
		rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, with(func(r *putBucketRequest) { r.Region = "eu-west-1" }))
		requireBucketError(t, rec, http.StatusConflict, CodeConflict)
	})

	t.Run("the marker is checked against the requested settings", func(t *testing.T) {
		tester := &fakeBucketTester{}
		deps := Deps{Buckets: existing(), TenantContent: fakeContentChecker{has: true}, BucketTester: tester}
		bucketAdminRequest(putBucketHandler(deps), http.MethodPut, with(func(r *putBucketRequest) { r.Region = "eu-west-1"; r.SecretAccessKey = "new-secret" }))
		if len(tester.verified) != 1 || tester.verified[0].Region != "eu-west-1" || tester.verified[0].Name != "acme" || tester.verified[0].SecretAccessKey != "new-secret" {
			t.Fatalf("verified = %+v, want the candidate settings", tester.verified)
		}
	})

	switchToRole := putBucketRequest{Bucket: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeAssumeRole, RoleARN: "arn:aws:iam::123456789012:role/kurra-bucket"}
	staticWithID := func() *fakeBucketStore {
		s := existing()
		b := s.byTenant["t1"]
		b.ExternalID = "kurra_ext_kept"
		s.byTenant["t1"] = b
		return s
	}

	t.Run("a static bucket with content switches to a role with its stored external id", func(t *testing.T) {
		tester := &fakeBucketTester{}
		deps := Deps{Buckets: staticWithID(), TenantContent: fakeContentChecker{has: true}, BucketTester: tester, AWSAssumerRoleARN: "arn:aws:iam::999999999999:role/kurra"}
		rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, switchToRole)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(tester.verified) != 1 || tester.verified[0].AuthMode != bucket.AuthModeAssumeRole ||
			tester.verified[0].RoleARN != switchToRole.RoleARN || tester.verified[0].ExternalID != "kurra_ext_kept" {
			t.Fatalf("verified = %+v, want the role with the stored external id", tester.verified)
		}
		stored, _ := deps.Buckets.GetBucket(t.Context(), "t1")
		if stored.AuthMode != bucket.AuthModeAssumeRole || stored.ExternalID != "kurra_ext_kept" {
			t.Fatalf("stored = %+v, want assume_role keeping its external id", stored)
		}
		var resp bucketResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !strings.Contains(resp.TrustPolicy, "kurra_ext_kept") {
			t.Fatalf("trust policy = %q, want the stored external id", resp.TrustPolicy)
		}
	})

	t.Run("a switch to a role that can't read the bucket is refused and changes nothing", func(t *testing.T) {
		deps := Deps{Buckets: staticWithID(), TenantContent: fakeContentChecker{has: true}, BucketTester: &fakeBucketTester{markerErr: bucket.ErrNoExternalID}, AWSAssumerRoleARN: "arn:aws:iam::999999999999:role/kurra"}
		rec := bucketAdminRequest(putBucketHandler(deps), http.MethodPut, switchToRole)
		requireBucketError(t, rec, http.StatusConflict, CodeConflict)
		if !strings.Contains(rec.Body.String(), "no external ID") {
			t.Fatalf("body = %s, want the external ID reason", rec.Body.String())
		}
		stored, _ := deps.Buckets.GetBucket(t.Context(), "t1")
		if stored.AuthMode != bucket.AuthModeStatic {
			t.Fatalf("stored = %+v, want it still static", stored)
		}
	})
}

func TestAssumeRolePolicies(t *testing.T) {
	const assumer = "arn:aws:iam::999999999999:role/kurra"
	const role = "arn:aws:iam::123456789012:role/kurra-bucket"
	staticBucket := func(externalID string) *fakeBucketStore {
		return &fakeBucketStore{
			byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "acme", Region: "us-east-1", AuthMode: bucket.AuthModeStatic, AccessKeyID: "AKIA", ExternalID: externalID}},
			secrets:  map[string]string{"t1": "s"},
		}
	}

	t.Run("returns policies built from the stored bucket and changes nothing", func(t *testing.T) {
		store := staticBucket("kurra_ext_kept")
		before := store.byTenant["t1"]
		rec := bucketAdminRequest(assumeRolePoliciesHandler(Deps{Buckets: store, AWSAssumerRoleARN: assumer}), http.MethodPost, assumeRolePoliciesRequest{RoleARN: role})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got assumeRolePoliciesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ExternalID != "kurra_ext_kept" {
			t.Fatalf("external_id = %q", got.ExternalID)
		}
		if got.TrustPolicy != trustPolicyJSON(assumer, "kurra_ext_kept") {
			t.Fatalf("trust_policy = %s", got.TrustPolicy)
		}
		if got.BucketPolicy != bucketPolicyJSON(role, "acme") {
			t.Fatalf("bucket_policy = %s", got.BucketPolicy)
		}
		if store.byTenant["t1"] != before {
			t.Fatalf("the stored bucket changed: %+v", store.byTenant["t1"])
		}
	})

	t.Run("a bucket without an external id yet is a conflict", func(t *testing.T) {
		rec := bucketAdminRequest(assumeRolePoliciesHandler(Deps{Buckets: staticBucket(""), AWSAssumerRoleARN: assumer}), http.MethodPost, assumeRolePoliciesRequest{RoleARN: role})
		requireBucketError(t, rec, http.StatusConflict, CodeConflict)
	})

	t.Run("no bucket is bucket_not_configured", func(t *testing.T) {
		rec := bucketAdminRequest(assumeRolePoliciesHandler(Deps{Buckets: &fakeBucketStore{}, AWSAssumerRoleARN: assumer}), http.MethodPost, assumeRolePoliciesRequest{RoleARN: role})
		requireBucketError(t, rec, http.StatusNotFound, CodeBucketNotConfigured)
	})

	t.Run("a malformed role arn is a validation error", func(t *testing.T) {
		rec := bucketAdminRequest(assumeRolePoliciesHandler(Deps{Buckets: staticBucket("kurra_ext_kept"), AWSAssumerRoleARN: assumer}), http.MethodPost, assumeRolePoliciesRequest{RoleARN: "kurra-bucket"})
		requireBucketError(t, rec, http.StatusUnprocessableEntity, CodeValidationError)
	})

	t.Run("a deployment without an assumer role is a validation error", func(t *testing.T) {
		rec := bucketAdminRequest(assumeRolePoliciesHandler(Deps{Buckets: staticBucket("kurra_ext_kept")}), http.MethodPost, assumeRolePoliciesRequest{RoleARN: role})
		requireBucketError(t, rec, http.StatusUnprocessableEntity, CodeValidationError)
	})
}

func TestDeleteBucket_RefusedWhileTheTenantHasContent(t *testing.T) {
	cases := []struct {
		name       string
		content    catalog.ContentChecker
		wantStatus int
	}{
		{"no content", fakeContentChecker{}, http.StatusNoContent},
		{"has content", fakeContentChecker{has: true}, http.StatusConflict},
		{"no content checker counts as content", nil, http.StatusConflict},
		{"content lookup fails", fakeContentChecker{err: errors.New("db down")}, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auditLogger, auditStore := newRecordingAudit()
			store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "acme", Region: "us-east-1"}}}
			deps := Deps{Buckets: store, TenantContent: tc.content, Audit: auditLogger}

			rec := bucketAdminRequest(deleteBucketHandler(deps), http.MethodDelete, nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			_, err := store.GetBucket(t.Context(), "t1")
			if deleted := errors.Is(err, bucket.ErrNotFound); deleted != (tc.wantStatus == http.StatusNoContent) {
				t.Fatalf("bucket deleted = %v after status %d", deleted, rec.Code)
			}
			if tc.wantStatus == http.StatusConflict && (len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionBucketRefused) {
				t.Fatalf("audit events = %+v, want one %s", auditStore.events, audit.ActionBucketRefused)
			}
		})
	}
}

func TestBucketPolicyHasTwoStatements(t *testing.T) {
	doc := bucketPolicyJSON("arn:aws:iam::123456789012:role/kurra", "my-bucket")
	var parsed struct {
		Statement []struct {
			Action   []string
			Resource string
		}
	}
	if err := json.Unmarshal([]byte(doc), &parsed); err != nil {
		t.Fatalf("policy is not JSON: %v", err)
	}
	if len(parsed.Statement) != 2 {
		t.Fatalf("statements = %d, want 2:\n%s", len(parsed.Statement), doc)
	}
	list, objects := parsed.Statement[0], parsed.Statement[1]
	if !slices.Equal(list.Action, []string{"s3:ListBucket", "s3:ListBucketMultipartUploads"}) || list.Resource != "arn:aws:s3:::my-bucket" {
		t.Fatalf("first statement = %+v, want the listings on the bucket", list)
	}
	if objects.Resource != "arn:aws:s3:::my-bucket/*" || !slices.Equal(objects.Action, []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"}) {
		t.Fatalf("second statement = %+v, want the object actions on /*", objects)
	}
}
