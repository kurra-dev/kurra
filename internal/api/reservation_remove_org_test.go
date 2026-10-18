package api

import (
	"net/http"
	"testing"
)

// An organization-wide reservation needs org_settings:write to create, so it
// needs it to remove too: otherwise a tenant's registries:admin lifts the
// organization's namespace protection for every sibling tenant's mirrors.
func TestReservations_TenantAdminCannotRemoveOrganizationWide(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("maven", "a"))
	r, err := e.rs.Add(t.Context(), "t1", reg.ID, "com.acme", "u-org-owner")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if r.TenantOnly {
		t.Fatal("seeded reservation is tenant-only")
	}

	rec := e.do(http.MethodDelete, resPath("t1", reg.ID)+"/"+r.ID, "tok-admin", nil)

	if rec.Code == http.StatusNoContent {
		t.Fatalf("a tenant admin without org_settings:write removed an organization-wide reservation (status %d)", rec.Code)
	}
}
