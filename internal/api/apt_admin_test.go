package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestIsValidAptUpstreamSlug(t *testing.T) {
	cases := []struct {
		slug string
		want bool
	}{
		{"debian", true},
		{"debian-main", true},
		{"debian_main.v2", true},
		{"", false},
		{".", false},
		{"..", false},
		{"has/slash", false},
		{"has space", false},
		{"has\ttab", false},
	}
	for _, c := range cases {
		if got := IsValidAptUpstreamSlug(c.slug); got != c.want {
			t.Errorf("IsValidAptUpstreamSlug(%q) = %v, want %v", c.slug, got, c.want)
		}
	}
}

func TestIsValidAptUpstreamBase(t *testing.T) {
	cases := []struct {
		base string
		want bool
	}{
		{"https://deb.debian.org/debian", true},
		{"http://internal-mirror.example.com/debian", true},
		{"", false},
		{"deb.debian.org/debian", false},                   // no scheme
		{"ftp://deb.debian.org/debian", false},             // not http(s)
		{"https://", false},                                // no host
		{"https://user:pass@deb.debian.org/debian", false}, // embedded credentials
	}
	ctx := context.Background()
	for _, c := range cases {
		if got := IsValidAptUpstreamBase(ctx, "", c.base); got != c.want {
			t.Errorf("IsValidAptUpstreamBase(%q) = %v, want %v", c.base, got, c.want)
		}
	}
}

// newAptUpstreamAdminContext builds a *gin.Context for a direct
// handler-invocation test, same pattern as maven_test.go's
// newTestContext/callHandler — with tenant_id already bound as a path
// param and a principal for that same tenant already set (the common
// case; tests that need a mismatch override it after).
func newAptUpstreamAdminContext(t *testing.T, method, path string, req *createAptUpstreamRequest, tenantID string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	if req != nil {
		c.Request = httptest.NewRequest(method, path, adminJSONBody(req))
		c.Request.Header.Set("Content-Type", "application/json")
	} else {
		c.Request = httptest.NewRequest(method, path, nil)
	}
	c.Params = gin.Params{{Key: "tenant_id", Value: tenantID}}
	c.Set(principalContextKey, auth.Principal{TenantID: tenantID})
	return c, rec
}

func TestCreateAptUpstreamHandler_OK(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
	upstreams := newFakeAptUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}

	req := &createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}
	c, rec := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", req, "t1")
	createAptUpstreamHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	if n, _ := upstreams.CountUpstreams(t.Context(), "t1"); n != 1 {
		t.Fatalf("CountUpstreams = %d, want 1", n)
	}
}

func TestCreateAptUpstreamHandler_ValidationErrors(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}

	cases := []struct {
		name string
		req  createAptUpstreamRequest
	}{
		{"missing name", createAptUpstreamRequest{Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}},
		{"missing slug", createAptUpstreamRequest{Name: "Debian", UpstreamBase: "https://deb.debian.org/debian"}},
		{"slug with slash", createAptUpstreamRequest{Name: "Debian", Slug: "de/bian", UpstreamBase: "https://deb.debian.org/debian"}},
		{"missing upstream_base", createAptUpstreamRequest{Name: "Debian", Slug: "debian"}},
		{"upstream_base no scheme", createAptUpstreamRequest{Name: "Debian", Slug: "debian", UpstreamBase: "deb.debian.org/debian"}},
		// Regression test for the SSRF fix (Finding 4,
		// the 2026-09-22 security audit): a loopback upstream_base
		// must be rejected the same way a malformed one is.
		{"upstream_base is loopback", createAptUpstreamRequest{Name: "Evil", Slug: "evil", UpstreamBase: "http://127.0.0.1:8899"}},
		{"upstream_base is a cloud metadata address", createAptUpstreamRequest{Name: "Evil", Slug: "evil2", UpstreamBase: "http://169.254.169.254/latest/meta-data/"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstreams := newFakeAptUpstreamStore()
			deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}
			c, rec := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", &tc.req, "t1")
			createAptUpstreamHandler(deps)(c)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCreateAptUpstreamHandler_DuplicateSlugConflict(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
	upstreams := newFakeAptUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}
	req := createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}

	c1, rec1 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", &req, "t1")
	createAptUpstreamHandler(deps)(c1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first create: status = %d, want 201 (body: %s)", rec1.Code, rec1.Body.String())
	}

	c2, rec2 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", &req, "t1")
	createAptUpstreamHandler(deps)(c2)
	if rec2.Code != http.StatusConflict {
		t.Fatalf("second create (same slug): status = %d, want 409 (body: %s)", rec2.Code, rec2.Body.String())
	}
}

// TestCreateAptUpstreamHandler_SameSlugDifferentTenant confirms slug
// uniqueness is scoped per tenant, not global — the admin API's own
// behavior should match aptupstream.Store's (see its postgres test,
// TestCreateUpstream_SlugScoping).
func TestCreateAptUpstreamHandler_SameSlugDifferentTenant(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", MaxUpstreams: 10},
		"t2": {ID: "t2", MaxUpstreams: 10},
	}}
	upstreams := newFakeAptUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}
	req := createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}

	c1, rec1 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", &req, "t1")
	createAptUpstreamHandler(deps)(c1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("tenant t1 create: status = %d, want 201 (body: %s)", rec1.Code, rec1.Body.String())
	}

	c2, rec2 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t2/apt-upstreams", &req, "t2")
	createAptUpstreamHandler(deps)(c2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("tenant t2 create (same slug, different tenant): status = %d, want 201 (body: %s)", rec2.Code, rec2.Body.String())
	}
}

func TestCreateAptUpstreamHandler_QuotaExceeded(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 1}}}
	upstreams := newFakeAptUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}

	req1 := &createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}
	c1, rec1 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", req1, "t1")
	createAptUpstreamHandler(deps)(c1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first create: status = %d, want 201 (body: %s)", rec1.Code, rec1.Body.String())
	}

	req2 := &createAptUpstreamRequest{Name: "Ubuntu main", Slug: "ubuntu", UpstreamBase: "https://archive.ubuntu.com/ubuntu"}
	c2, rec2 := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", req2, "t1")
	createAptUpstreamHandler(deps)(c2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("second create (at MaxUpstreams=1): status = %d, want 403 (body: %s)", rec2.Code, rec2.Body.String())
	}
}

func TestListAptUpstreamsHandler_TenantScoped(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}, "t2": {ID: "t2"}}}
	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: "https://deb.debian.org/debian"})
	upstreams.set("t2", "ubuntu", aptupstream.Upstream{ID: "up2", UpstreamBase: "https://archive.ubuntu.com/ubuntu"})
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}

	c, rec := newAptUpstreamAdminContext(t, http.MethodGet, "/api/v1/tenants/t1/apt-upstreams", nil, "t1")
	listAptUpstreamsHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "\"debian\"") || strings.Contains(body, "\"ubuntu\"") {
		t.Fatalf("expected only t1's own upstream (debian) in the response, got: %s", body)
	}
}

func TestDeleteAptUpstreamHandler_OK(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: "https://deb.debian.org/debian"})
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}

	c, rec := newAptUpstreamAdminContext(t, http.MethodDelete, "/api/v1/tenants/t1/apt-upstreams/up1", nil, "t1")
	c.Params = append(c.Params, gin.Param{Key: "upstream_id", Value: "up1"})
	deleteAptUpstreamHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if n, _ := upstreams.CountUpstreams(t.Context(), "t1"); n != 0 {
		t.Fatalf("CountUpstreams after delete = %d, want 0", n)
	}
}

// TestAptUpstreamHandlers_RecordAudit confirms create/delete both write
// an audit.Event (previously neither did at all) with the right
// Actor/Action/TenantID, and that a failed create never does.
func TestAptUpstreamHandlers_RecordAudit(t *testing.T) {
	t.Run("create records credential.set-shaped tenant.audit on success", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, AptUpstreams: newFakeAptUpstreamStore(), Audit: auditLogger}

		req := &createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}
		c, rec := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", req, "t1")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
		createAptUpstreamHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		got := auditStore.events[0]
		if got.Actor != "u1" || got.Action != audit.ActionAptUpstreamCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=u1 action=%s tenant_id=t1", got, audit.ActionAptUpstreamCreate)
		}
	})

	t.Run("create records nothing on a slug conflict", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
		upstreams := newFakeAptUpstreamStore()
		upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1"})
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams, Audit: auditLogger}

		req := &createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}
		c, rec := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t1/apt-upstreams", req, "t1")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
		createAptUpstreamHandler(deps)(c)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 0 {
			t.Fatalf("got %d audit events on a failed create, want 0: %+v", len(auditStore.events), auditStore.events)
		}
	})

	t.Run("delete records audit.Event on success", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		upstreams := newFakeAptUpstreamStore()
		upstreams.set("t1", "debian", aptupstream.Upstream{ID: "up1"})
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams, Audit: auditLogger}

		c, rec := newAptUpstreamAdminContext(t, http.MethodDelete, "/api/v1/tenants/t1/apt-upstreams/up1", nil, "t1")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})
		c.Params = append(c.Params, gin.Param{Key: "upstream_id", Value: "up1"})
		deleteAptUpstreamHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionAptUpstreamDelete {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionAptUpstreamDelete)
		}
	})
}

// TestAptUpstreamHandlers_RejectTenantMismatch confirms all three
// handlers refuse to act when the path's tenant_id doesn't match the
// calling principal's own tenant — SameAdminTenant's check, exercised
// once per handler so a future regression in any one of them (not
// calling SameAdminTenant at all, say) is caught.
func TestAptUpstreamHandlers_RejectTenantMismatch(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}, "t-other": {ID: "t-other"}}}
	upstreams := newFakeAptUpstreamStore()
	upstreams.set("t-other", "debian", aptupstream.Upstream{ID: "up1", UpstreamBase: "https://deb.debian.org/debian"})
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams}

	t.Run("create", func(t *testing.T) {
		req := &createAptUpstreamRequest{Name: "Debian main", Slug: "debian", UpstreamBase: "https://deb.debian.org/debian"}
		c, rec := newAptUpstreamAdminContext(t, http.MethodPost, "/api/v1/tenants/t-other/apt-upstreams", req, "t-other")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"}) // principal is t1, path names t-other
		createAptUpstreamHandler(deps)(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("list", func(t *testing.T) {
		c, rec := newAptUpstreamAdminContext(t, http.MethodGet, "/api/v1/tenants/t-other/apt-upstreams", nil, "t-other")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		listAptUpstreamsHandler(deps)(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("delete", func(t *testing.T) {
		c, rec := newAptUpstreamAdminContext(t, http.MethodDelete, "/api/v1/tenants/t-other/apt-upstreams/up1", nil, "t-other")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
		c.Params = append(c.Params, gin.Param{Key: "upstream_id", Value: "up1"})
		deleteAptUpstreamHandler(deps)(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
		if n, _ := upstreams.CountUpstreams(t.Context(), "t-other"); n != 1 {
			t.Fatalf("row should not have been deleted across the tenant mismatch, CountUpstreams = %d, want 1", n)
		}
	})
}
