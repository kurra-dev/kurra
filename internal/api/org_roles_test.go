package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/orgaccess/orgaccesstest"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func decodeOrgRoles(t *testing.T, body []byte) []orgRoleDefinition {
	t.Helper()
	var out struct {
		Data []orgRoleDefinition `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v: %s", err, body)
	}
	return out.Data
}

func TestListOrgRoles(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		f := newMembershipsFixture(advanced)
		viewer := resolveWith(orgaccesstest.Role(memOrg, memTarget, tenancy.OrgRoleViewer),
			auth.Principal{UserID: memTarget, OrganizationID: memOrg, TenantID: "t1", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)})
		rec := membershipRequest(listOrgRolesHandler(f.deps), http.MethodGet, "", viewer)
		if rec.Code != http.StatusOK {
			t.Fatalf("advanced=%v: status = %d: %s", advanced, rec.Code, rec.Body.String())
		}
		roles := decodeOrgRoles(t, rec.Body.Bytes())
		want := []tenancy.OrgRole{tenancy.OrgRoleOwner, tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer}
		if len(roles) != len(want) {
			t.Fatalf("roles = %+v", roles)
		}
		for i, r := range roles {
			if r.Role != want[i] {
				t.Errorf("roles[%d] = %s, want %s", i, r.Role, want[i])
			}
			if !slices.IsSorted(r.Permissions) {
				t.Errorf("%s permissions not sorted: %v", r.Role, r.Permissions)
			}
			if len(r.Permissions) != len(orgaccess.Permissions(r.Role)) {
				t.Errorf("%s permissions = %v, want %v", r.Role, r.Permissions, orgaccess.Permissions(r.Role))
			}
			wantLicensed := r.Role == tenancy.OrgRoleOwner || advanced
			if r.Licensed != wantLicensed {
				t.Errorf("advanced=%v: %s licensed = %v, want %v", advanced, r.Role, r.Licensed, wantLicensed)
			}
		}
		if !slices.Contains(roles[2].Permissions, string(rbac.PermissionOrganizationsRead)) ||
			slices.Contains(roles[2].Permissions, string(rbac.PermissionOrgAuditRead)) {
			t.Errorf("viewer permissions = %v", roles[2].Permissions)
		}
	}
}

func TestListOrgRoles_NeedsOrganizationsRead(t *testing.T) {
	f := newMembershipsFixture(true)
	rec := membershipRequest(listOrgRolesHandler(f.deps), http.MethodGet, "", tenantAdminPrincipal)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}
