package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// settingsOrgStore keeps what SetSettings writes, so a test can read the
// merged map back. It has no PatchSettings: the handler falls back to
// read-modify-write.
type settingsOrgStore struct{ *fakeAdminOrgStore }

func (s settingsOrgStore) SetSettings(_ context.Context, id string, settings map[string]any) error {
	o := s.organizations[id]
	o.Settings = settings
	s.organizations[id] = o
	return nil
}

// patchingOrgStore additionally has the atomic PatchSettings capability.
type patchingOrgStore struct {
	settingsOrgStore
	patched bool
}

func (s *patchingOrgStore) PatchSettings(ctx context.Context, id string, set map[string]any, remove []string) (map[string]any, error) {
	s.patched = true
	o := s.organizations[id]
	merged := map[string]any{}
	for k, v := range o.Settings {
		merged[k] = v
	}
	for _, k := range remove {
		delete(merged, k)
	}
	for k, v := range set {
		merged[k] = v
	}
	o.Settings = merged
	s.organizations[id] = o
	return merged, nil
}

func patchSettings(t *testing.T, deps Deps, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPatch, "/api/v1/organizations/org1/settings", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: "u1"}, tenancy.OrgRoleOwner))
	patchOrgSettingsHandler(deps)(c)
	return rec
}

func TestPatchOrgSettingsHandler_Merge(t *testing.T) {
	start := map[string]any{"token_max_lifetime_days": float64(30), "delivery_mode": "proxy", "disabled_ecosystems": []any{"npm"}}
	body := `{"settings":{"workload_identity_token_ttl_seconds":600,"delivery_mode":null}}`
	want := map[string]any{
		"token_max_lifetime_days":             float64(30),
		"disabled_ecosystems":                 []any{"npm"},
		"workload_identity_token_ttl_seconds": float64(600),
	}

	stores := map[string]func() (org.Store, func() map[string]any){
		"read-modify-write fallback": func() (org.Store, func() map[string]any) {
			s := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Settings: start}}}}
			return s, func() map[string]any { return s.organizations["org1"].Settings }
		},
		"atomic patcher": func() (org.Store, func() map[string]any) {
			s := &patchingOrgStore{settingsOrgStore: settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Settings: start}}}}}
			return s, func() map[string]any { return s.organizations["org1"].Settings }
		},
	}
	for name, mk := range stores {
		t.Run(name, func(t *testing.T) {
			store, stored := mk()
			auditLogger, auditStore := newRecordingAudit()
			rec := patchSettings(t, Deps{Org: store, Audit: auditLogger}, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("response = %v, want %v", got, want)
			}
			if !reflect.DeepEqual(stored(), want) {
				t.Fatalf("stored = %v, want %v", stored(), want)
			}
			if len(auditStore.events) != 1 || auditStore.events[0].Action != audit.ActionOrganizationSettingsUpdate {
				t.Fatalf("audit events = %+v, want one settings update", auditStore.events)
			}
			ev := auditStore.events[0]
			if ev.Detail != "" || auditFieldJSON(ev, "keys") != `["workload_identity_token_ttl_seconds"]` ||
				auditFieldJSON(ev, "removed") != `["delivery_mode"]` {
				t.Fatalf("audit metadata = %v, want the keys set and removed", ev.Metadata)
			}
			if got, want := auditFieldJSON(ev, "changes"),
				`{"delivery_mode":{"new":null,"old":"proxy"},"workload_identity_token_ttl_seconds":{"new":600,"old":null}}`; got != want {
				t.Fatalf("audit changes = %s, want %s", got, want)
			}
		})
	}
}

func TestPatchOrgSettingsHandler_Validation(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		field string
	}{
		{"ttl below range", `{"settings":{"workload_identity_token_ttl_seconds":30}}`, "workload_identity_token_ttl_seconds"},
		{"ttl above range", `{"settings":{"workload_identity_token_ttl_seconds":7200}}`, "workload_identity_token_ttl_seconds"},
		{"ttl fractional", `{"settings":{"workload_identity_token_ttl_seconds":90.5}}`, "workload_identity_token_ttl_seconds"},
		{"ttl wrong type", `{"settings":{"workload_identity_token_ttl_seconds":"900"}}`, "workload_identity_token_ttl_seconds"},
		{"ceiling not positive", `{"settings":{"token_max_lifetime_days":0}}`, "token_max_lifetime_days"},
		{"ceiling wrong type", `{"settings":{"token_max_lifetime_days":"soon"}}`, "token_max_lifetime_days"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Settings: map[string]any{"keep": true}}}}}
			rec := patchSettings(t, Deps{Org: store}, tc.body)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tc.field) {
				t.Fatalf("status = %d body = %s, want 422 naming %s", rec.Code, rec.Body.String(), tc.field)
			}
			if !reflect.DeepEqual(store.organizations["org1"].Settings, map[string]any{"keep": true}) {
				t.Fatalf("settings changed despite the rejection")
			}
		})
	}

	t.Run("null removes a bounded key without validating it", func(t *testing.T) {
		store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Settings: map[string]any{"workload_identity_token_ttl_seconds": float64(600)}}}}}
		rec := patchSettings(t, Deps{Org: store}, `{"settings":{"workload_identity_token_ttl_seconds":null}}`)
		if rec.Code != http.StatusOK || len(store.organizations["org1"].Settings) != 0 {
			t.Fatalf("status = %d settings = %v, want 200 and an empty map", rec.Code, store.organizations["org1"].Settings)
		}
	})

	t.Run("accepts the bounds", func(t *testing.T) {
		for _, v := range []string{"60", "3600"} {
			store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
			if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"workload_identity_token_ttl_seconds":`+v+`}}`); rec.Code != http.StatusOK {
				t.Fatalf("ttl %s: status = %d, want 200 (body: %s)", v, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("a missing settings object is a bad request", func(t *testing.T) {
		store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
		if rec := patchSettings(t, Deps{Org: store}, `{}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("a null settings object is a bad request", func(t *testing.T) {
		store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
		if rec := patchSettings(t, Deps{Org: store}, `{"settings":null}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("an oversized body is refused", func(t *testing.T) {
		store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1", Settings: map[string]any{"keep": true}}}}}
		rec := patchSettings(t, Deps{Org: store}, `{"settings":{"a":"`+strings.Repeat("a", DefaultJSONBodyLimit)+`"}}`)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413 (body: %.200s)", rec.Code, rec.Body.String())
		}
		if !reflect.DeepEqual(store.organizations["org1"].Settings, map[string]any{"keep": true}) {
			t.Fatalf("settings changed despite the rejection")
		}
	})

	t.Run("404 for an unknown organization", func(t *testing.T) {
		store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{}}}
		if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"a":1}}`); rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestPatchOrgSettingsHandler_RequiresWrite(t *testing.T) {
	store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPatch, "/api/v1/organizations/org1/settings", strings.NewReader(`{"settings":{"a":1}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: "u1"}, tenancy.OrgRoleViewer))
	patchOrgSettingsHandler(Deps{Org: store})(c)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for a viewer", rec.Code)
	}
}

func TestPutOrgSettingsHandler_ValidatesWorkloadIdentityTTL(t *testing.T) {
	store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/organizations/org1/settings", strings.NewReader(`{"settings":{"workload_identity_token_ttl_seconds":5}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "org_id", Value: "org1"}}
	c.Set(principalContextKey, withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: "u1"}, tenancy.OrgRoleOwner))
	putOrgSettingsHandler(Deps{Org: store})(c)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
}
