package api

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/org"
)

// min_age_first_seen decides whether the organization's minimum release age
// holds a version a publisher backdated, so a tenant cannot set it for
// itself; the organization can, with a valid value, and the write is audited
// with the value.
func TestMinAgeFirstSeen_OrgOnlyAndChecked(t *testing.T) {
	if rec := putTenantSettingsRaw(t, `{"settings":{"min_age_first_seen":"off"}}`); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "min_age_first_seen") {
		t.Fatalf("tenant PUT: status = %d, want 422 naming the key (body: %s)", rec.Code, rec.Body.String())
	}

	store := settingsOrgStore{&fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}}
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"min_age_first_seen":"sometimes"}}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("org PATCH, bad value: status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
	}
	if rec := patchSettings(t, Deps{Org: store}, `{"settings":{"min_age_first_seen":"off"}}`); rec.Code != http.StatusOK {
		t.Fatalf("org PATCH: status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := store.organizations["org1"].Settings["min_age_first_seen"]; got != "off" {
		t.Fatalf("stored min_age_first_seen = %v", got)
	}

	set := map[string]any{"min_age_first_seen": "off"}
	got := settingsAuditMetadata(nil, nil, set, set, nil)
	if !reflect.DeepEqual(got["changes"], map[string]any{"min_age_first_seen": map[string]any{"old": nil, "new": "off"}}) {
		t.Fatalf("audit metadata = %v, want the value recorded", got)
	}
}
