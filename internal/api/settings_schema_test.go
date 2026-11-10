package api

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func putTenantSettingsRaw(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	deps := Deps{
		Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}},
		Org:     &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
	putTenantSettingsHandler(deps)(c)
	return rec
}

// A misspelled setting would be stored and never read. It is refused, naming
// the key it was probably meant to be.
func TestSettingsWrite_ATypoIsRefusedWithASuggestion(t *testing.T) {
	rec := putTenantSettingsRaw(t, `{"settings":{"governance_fail_closd":true}}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "governance_fail_closd") || !strings.Contains(body, "governance_fail_closed") {
		t.Fatalf("the refusal should name the typo and the key meant: %s", body)
	}
}

// A value of the wrong type is ignored by every reader, so it is refused too.
func TestSettingsWrite_AWrongTypedValueIsRefused(t *testing.T) {
	for _, body := range []string{
		`{"settings":{"governance_fail_closed":"yes"}}`,
		`{"settings":{"disabled_ecosystems":"npm"}}`,
		`{"settings":{"rate_limit_rps":"fast"}}`,
		`{"settings":{"fetch_mode":"sideways"}}`,
	} {
		if rec := putTenantSettingsRaw(t, body); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422 (body: %s)", body, rec.Code, rec.Body.String())
		}
	}
}

func TestSettingsWrite_ValidSettingsAreAccepted(t *testing.T) {
	rec := putTenantSettingsRaw(t, `{"settings":{"governance_fail_closed":true,"disabled_ecosystems":["npm"],"fetch_mode":"direct"}}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if h := rec.Header().Get("X-Kurra-Unknown-Settings"); h != "" {
		t.Fatalf("unknown settings header = %q on a write with only known keys", h)
	}
}

// A key that is nowhere near a known one is stored, and the response says it
// is not one kurra knows, so a deployment's own keys keep working.
func TestSettingsWrite_AFarUnknownKeyIsAcceptedAndReported(t *testing.T) {
	rec := putTenantSettingsRaw(t, `{"settings":{"company_note":"x","governance_fail_closed":true}}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}
	if h := rec.Header().Get("X-Kurra-Unknown-Settings"); h != "company_note" {
		t.Fatalf("X-Kurra-Unknown-Settings = %q, want company_note", h)
	}
}

// floor_exceptions decides whether an organization's floors bind a tenant's
// exceptions, so a tenant cannot set it for itself; the organization can, with
// a valid value, and the write is audited with the value.
func TestFloorExceptions_OrgOnlyAndChecked(t *testing.T) {
	if rec := putTenantSettingsRaw(t, `{"settings":{"floor_exceptions":"allow"}}`); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "floor_exceptions") {
		t.Fatalf("tenant PUT: status = %d, want 422 naming the key (body: %s)", rec.Code, rec.Body.String())
	}

	store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"floor_exceptions":"sometimes"}}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("org PATCH, bad value: status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"floor_exceptions":"allow"}}`); rec.Code != http.StatusOK {
		t.Fatalf("org PATCH: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := store.organizations["org1"].Settings["floor_exceptions"]; got != "allow" {
		t.Fatalf("stored floor_exceptions = %v", got)
	}

	set := map[string]any{"floor_exceptions": "forbid"}
	got := settingsAuditMetadata(nil, map[string]any{"floor_exceptions": "allow"}, set, set, nil)
	if !reflect.DeepEqual(got["changes"], map[string]any{"floor_exceptions": map[string]any{"old": "allow", "new": "forbid"}}) {
		t.Fatalf("audit metadata = %v, want the old and new value recorded", got)
	}
}

func TestSettingsPatch_ChecksTheKeysBeingSet(t *testing.T) {
	store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"advisory_block_enable":true}}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("typo: status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	// Removing a key (null) never fails the type check, and an unknown key can still be removed.
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"governance_fail_closed":null,"old_unknown_key":null}}`); rec.Code != http.StatusOK {
		t.Fatalf("removal: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
}
