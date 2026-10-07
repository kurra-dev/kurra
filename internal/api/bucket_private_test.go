package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestPutBucket_AllowPrivateEndpointNeedsEntitlement(t *testing.T) {
	body := `{"bucket":"b","region":"us-east-1","auth_mode":"static","access_key_id":"AKIA","secret_access_key":"s","endpoint":"http://10.1.2.3:9000","allow_private_endpoint":true}`
	held := &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeaturePrivateNetworkAllowlist: true}}
	tests := []struct {
		name     string
		ent      entitlement.Checker
		orgOwner bool
		status   int
	}{
		{"no entitlement checker", nil, true, http.StatusForbidden},
		{"feature not held", &fakeEntitlementChecker{}, true, http.StatusForbidden},
		{"lookup error", &fakeEntitlementChecker{err: errors.New("boom")}, true, http.StatusInternalServerError},
		{"feature held", held, true, http.StatusOK},
		{"feature held, tenant admin without an org membership", held, false, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := Deps{Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{}}, Entitlement: tt.ent}
			principal := auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "tenant-admin", Role: tenancy.RoleAdmin, Permissions: map[string]struct{}{}}
			if tt.orgOwner {
				principal.UserID = testOrgOwner
				principal = withOrgRolePermissions(principal, tenancy.OrgRoleOwner)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/bucket", bytes.NewReader([]byte(body)))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, principal)
			putBucketHandler(deps)(c)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.status, rec.Body.String())
			}
		})
	}
}

func TestBucketTestConnection_ReasonIsClassified(t *testing.T) {
	raw := errors.New("dial tcp 10.9.8.7:9000: AccessDenied for key AKIASECRET")
	store := &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": {TenantID: "t1", Name: "b", Region: "us-east-1"}}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/bucket/test-connection", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})
	bucketTestConnectionHandler(Deps{Buckets: store, BucketTester: &fakeBucketTester{result: bucket.TestResult{EndpointErr: raw}}})(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, leak := range []string{"10.9.8.7", "AKIASECRET", "dial tcp"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("response leaks %q: %s", leak, rec.Body.String())
		}
	}
	if !strings.Contains(rec.Body.String(), `"reason":"The bucket check failed`) {
		t.Fatalf("unexpected reason: %s", rec.Body.String())
	}
}
