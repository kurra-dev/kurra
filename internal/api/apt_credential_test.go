package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestCreateCredentialHandler_AcceptsAptEcosystem(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	credentials := newFakeCredentialStore()
	aptUpstreams := newFakeAptUpstreamStore()
	aptUpstreams.set("t1", "vendor", aptupstream.Upstream{ID: "up1", UpstreamBase: "https://vendor.example.com/apt"})
	deps := Deps{Tenancy: tenancyStore, Credentials: credentials, AptUpstreams: aptUpstreams}

	req := createCredentialRequest{Ecosystem: "apt", UpstreamID: "up1", Scheme: "basic", Username: "deploy", Secret: "vendor-token"}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/credentials", adminJSONBody(req))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	createCredentialHandler(deps)(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	resolved, err := credentials.GetCredential(t.Context(), "t1", "apt", "up1")
	if err != nil {
		t.Fatalf("GetCredential: %v", err)
	}
	if resolved.Secret != "vendor-token" || resolved.Username != "deploy" {
		t.Fatalf("unexpected stored credential: %+v", resolved)
	}
}

// TestCreateCredentialHandler_RejectsForeignTenantUpstreamID is a
// regression test for the cross-tenant credential-hijack fix
// (the 2026-09-22 security audit Finding 2): upstream_id must
// belong to the calling tenant, not just exist somewhere.
func TestCreateCredentialHandler_RejectsForeignTenantUpstreamID(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}, "t2": {ID: "t2"}}}
	credentials := newFakeCredentialStore()
	aptUpstreams := newFakeAptUpstreamStore()
	aptUpstreams.set("t2", "vendor", aptupstream.Upstream{ID: "up1", UpstreamBase: "https://vendor.example.com/apt"})
	deps := Deps{Tenancy: tenancyStore, Credentials: credentials, AptUpstreams: aptUpstreams}

	// t1 attempts to set a credential against t2's upstream_id.
	req := createCredentialRequest{Ecosystem: "apt", UpstreamID: "up1", Scheme: "basic", Username: "attacker", Secret: "attacker-secret"}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/credentials", adminJSONBody(req))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	createCredentialHandler(deps)(c)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	if _, err := credentials.GetCredential(t.Context(), "t1", "apt", "up1"); err == nil {
		t.Fatal("expected no credential to be stored for t1 against t2's upstream")
	}
}

func TestCreateCredentialHandler_AptRequiresUpstreamID(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	deps := Deps{Tenancy: tenancyStore, Credentials: newFakeCredentialStore()}

	req := createCredentialRequest{Ecosystem: "apt", UpstreamID: "", Scheme: "basic", Username: "deploy", Secret: "vendor-token"}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/credentials", adminJSONBody(req))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	createCredentialHandler(deps)(c)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestCredentialHandlers_RecordAudit confirms create (an upsert — also
// covers rotate) and delete both write an audit.Event, previously
// missing entirely for both.
func TestCredentialHandlers_RecordAudit(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Credentials: newFakeCredentialStore(), Audit: auditLogger}

		req := createCredentialRequest{Ecosystem: "npm", Scheme: "bearer", Secret: "s3cr3t"}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/credentials", adminJSONBody(req))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		createCredentialHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "u1" || got.Action != audit.ActionCredentialSet || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=u1 action=%s tenant_id=t1", got, audit.ActionCredentialSet)
		}
	})

	t.Run("create records nothing on a validation failure", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Credentials: newFakeCredentialStore(), Audit: auditLogger}

		req := createCredentialRequest{Ecosystem: "npm", Scheme: "bearer", Secret: ""} // missing secret
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/credentials", adminJSONBody(req))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		createCredentialHandler(deps)(c)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 0 {
			t.Fatalf("got %d audit events on a failed create, want 0", len(auditStore.events))
		}
	})

	t.Run("delete", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		credentials := newFakeCredentialStore()
		credentials.set("t1", "npm", "", credential.Resolved{Credential: credential.Credential{ID: "cred1"}})
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Credentials: credentials, Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/credentials/cred1", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "credential_id", Value: "cred1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		deleteCredentialHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionCredentialDelete {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionCredentialDelete)
		}
	})
}

// TestOCIUpstreamHandlers_RecordAudit confirms create/delete both write
// an audit.Event, previously missing entirely for both.
func TestOCIUpstreamHandlers_RecordAudit(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: 10}}}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Upstreams: newFakeUpstreamStore(), Audit: auditLogger}

		req := createUpstreamRequest{Name: "Docker Hub mirror", Hostname: "mirror.example.com", UpstreamHost: "registry-1.docker.io", Ecosystem: "docker"}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/upstreams", adminJSONBody(req))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		createUpstreamHandler(deps)(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("got %d audit events, want 1: %+v", len(auditStore.events), auditStore.events)
		}
		if got := auditStore.events[0]; got.Actor != "u1" || got.Action != audit.ActionUpstreamCreate || got.TenantID != "t1" {
			t.Fatalf("event = %+v, want actor=u1 action=%s tenant_id=t1", got, audit.ActionUpstreamCreate)
		}
	})

	t.Run("delete", func(t *testing.T) {
		tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
		upstreams := newFakeUpstreamStore()
		up, err := upstreams.CreateUpstream(t.Context(), "t1", "Docker Hub mirror", "mirror3.example.com", "registry-1.docker.io", "docker")
		if err != nil {
			t.Fatalf("CreateUpstream: %v", err)
		}
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams, Credentials: newFakeCredentialStore(), Audit: auditLogger}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/upstreams/"+up.ID, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "upstream_id", Value: up.ID}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1"})

		deleteUpstreamHandler(deps)(c)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionUpstreamDelete {
			t.Fatalf("events = %+v, want exactly one %s", auditStore.events, audit.ActionUpstreamDelete)
		}
	})
}

// TestDeleteUpstreamHandler_DeletesOrphanedCredential is a regression
// test for the cascade-delete fix the apt task list branch 5
// added: upstream_credentials.upstream_id lost its DB-level
// ON DELETE CASCADE in the apt_upstreams migration (it can no longer FK
// to a single table once apt_upstreams exists alongside oci_upstreams),
// so deleteUpstreamHandler now has to delete the credential itself.
func TestDeleteUpstreamHandler_DeletesOrphanedCredential(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	upstreams := newFakeUpstreamStore()
	credentials := newFakeCredentialStore()
	deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams, Credentials: credentials}

	up, err := upstreams.CreateUpstream(t.Context(), "t1", "Docker Hub mirror", "mirror.example.com", "registry-1.docker.io", "docker")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}
	if _, err := credentials.SetCredential(t.Context(), "t1", "docker", up.ID, "basic", "deploy", "hub-token"); err != nil {
		t.Fatalf("SetCredential: %v", err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/upstreams/"+up.ID, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "upstream_id", Value: up.ID}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	deleteUpstreamHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if _, err := credentials.GetCredential(t.Context(), "t1", "docker", up.ID); !errors.Is(err, credential.ErrNotFound) {
		t.Fatalf("GetCredential after upstream delete: got %v, want credential.ErrNotFound (credential should have been cleaned up)", err)
	}
}

// TestDeleteUpstreamHandler_NoCredentialConfigured_StillSucceeds
// confirms the common case (no credential ever configured for this
// upstream) doesn't trip on the new cascade-delete lookup.
func TestDeleteUpstreamHandler_NoCredentialConfigured_StillSucceeds(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	upstreams := newFakeUpstreamStore()
	deps := Deps{Tenancy: tenancyStore, Upstreams: upstreams, Credentials: newFakeCredentialStore()}

	up, err := upstreams.CreateUpstream(t.Context(), "t1", "Docker Hub mirror", "mirror2.example.com", "registry-1.docker.io", "docker")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/upstreams/"+up.ID, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "upstream_id", Value: up.ID}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	deleteUpstreamHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestDeleteAptUpstreamHandler_DeletesOrphanedCredential is apt's
// equivalent of TestDeleteUpstreamHandler_DeletesOrphanedCredential —
// same underlying fix, simpler here since an apt_upstreams row's
// ecosystem is always "apt" (no docker/helm ambiguity to resolve first).
func TestDeleteAptUpstreamHandler_DeletesOrphanedCredential(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	upstreams := newFakeAptUpstreamStore()
	credentials := newFakeCredentialStore()
	deps := Deps{Tenancy: tenancyStore, AptUpstreams: upstreams, Credentials: credentials}

	up, err := upstreams.CreateUpstream(t.Context(), "t1", "Debian main", "debian", "https://deb.debian.org/debian")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}
	if _, err := credentials.SetCredential(t.Context(), "t1", "apt", up.ID, "basic", "deploy", "vendor-token"); err != nil {
		t.Fatalf("SetCredential: %v", err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/apt-upstreams/"+up.ID, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}, {Key: "upstream_id", Value: up.ID}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

	deleteAptUpstreamHandler(deps)(c)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if _, err := credentials.GetCredential(t.Context(), "t1", "apt", up.ID); !errors.Is(err, credential.ErrNotFound) {
		t.Fatalf("GetCredential after upstream delete: got %v, want credential.ErrNotFound (credential should have been cleaned up)", err)
	}
}
