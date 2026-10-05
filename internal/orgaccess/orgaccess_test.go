package orgaccess_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type fakeReader struct {
	memberships map[string]tenancy.OrgRole // userID+"/"+orgID
	err         error
}

func (f fakeReader) GetMembership(_ context.Context, userID, organizationID string) (orgaccess.Membership, error) {
	if f.err != nil {
		return orgaccess.Membership{}, f.err
	}
	role, ok := f.memberships[userID+"/"+organizationID]
	if !ok {
		return orgaccess.Membership{}, orgaccess.ErrNotFound
	}
	return orgaccess.Membership{UserID: userID, OrganizationID: organizationID, Role: role}, nil
}

func TestCanActOnOrg_NoMembershipDenies(t *testing.T) {
	c := &orgaccess.Checker{Store: fakeReader{}}
	ok, err := c.CanActOnOrg(context.Background(), auth.Principal{UserID: "u1", OrganizationID: "o1", Role: tenancy.RoleAdmin}, "o1", tenancy.OrgRoleViewer)
	if err != nil || ok {
		t.Fatalf("tenant admin with no org membership: ok=%v err=%v, want denied", ok, err)
	}
}

func TestCanActOnOrg_RankComparison(t *testing.T) {
	roles := []tenancy.OrgRole{tenancy.OrgRoleViewer, tenancy.OrgRoleAuditor, tenancy.OrgRoleOwner}
	for hi, have := range roles {
		for mi, min := range roles {
			c := &orgaccess.Checker{Store: fakeReader{memberships: map[string]tenancy.OrgRole{"u1/o1": have}}}
			ok, err := c.CanActOnOrg(context.Background(), auth.Principal{UserID: "u1", OrganizationID: "o1"}, "o1", min)
			if err != nil {
				t.Fatalf("%s vs %s: %v", have, min, err)
			}
			if want := hi >= mi; ok != want {
				t.Errorf("have %s, min %s: ok=%v, want %v", have, min, ok, want)
			}
		}
	}
}

func TestCanActOnOrg_UnknownRolesDeny(t *testing.T) {
	c := &orgaccess.Checker{Store: fakeReader{memberships: map[string]tenancy.OrgRole{"u1/o1": "superuser", "u2/o1": tenancy.OrgRoleOwner}}}
	p1 := auth.Principal{UserID: "u1", OrganizationID: "o1"}
	if ok, _ := c.CanActOnOrg(context.Background(), p1, "o1", tenancy.OrgRoleViewer); ok {
		t.Error("an unknown stored role must not meet any minimum")
	}
	p2 := auth.Principal{UserID: "u2", OrganizationID: "o1"}
	if ok, _ := c.CanActOnOrg(context.Background(), p2, "o1", "superuser"); ok {
		t.Error("an unknown minimum must not be met")
	}
}

func TestCanActOnOrg_UnattributedAndForeignPrincipalsDeny(t *testing.T) {
	c := &orgaccess.Checker{Store: fakeReader{memberships: map[string]tenancy.OrgRole{"u1/o1": tenancy.OrgRoleOwner, "/o1": tenancy.OrgRoleOwner}}}
	cases := map[string]auth.Principal{
		"bootstrap token":         {OrganizationID: "o1", Role: tenancy.RoleAdmin, BootstrapToken: true},
		"workload identity token": {OrganizationID: "o1", Role: tenancy.RoleAdmin},
		"owner of another org":    {UserID: "u1", OrganizationID: "o2"},
	}
	for name, p := range cases {
		ok, err := c.CanActOnOrg(context.Background(), p, "o1", tenancy.OrgRoleViewer)
		if err != nil || ok {
			t.Errorf("%s: ok=%v err=%v, want denied", name, ok, err)
		}
	}
}

func TestCanActOnOrg_StoreErrorsFailClosed(t *testing.T) {
	boom := errors.New("boom")
	c := &orgaccess.Checker{Store: fakeReader{err: boom}}
	ok, err := c.CanActOnOrg(context.Background(), auth.Principal{UserID: "u1", OrganizationID: "o1"}, "o1", tenancy.OrgRoleViewer)
	if ok || !errors.Is(err, boom) {
		t.Fatalf("ok=%v err=%v, want denied with the store error", ok, err)
	}

	var nilChecker *orgaccess.Checker
	if ok, err := nilChecker.CanActOnOrg(context.Background(), auth.Principal{UserID: "u1", OrganizationID: "o1"}, "o1", tenancy.OrgRoleViewer); ok || err == nil {
		t.Fatalf("nil checker: ok=%v err=%v, want denied with an error", ok, err)
	}
}

func TestLicensedRoles(t *testing.T) {
	if orgaccess.Licensed(tenancy.OrgRoleOwner) {
		t.Error("owner must be available without a licence")
	}
	if !orgaccess.Licensed(tenancy.OrgRoleAuditor) || !orgaccess.Licensed(tenancy.OrgRoleViewer) {
		t.Error("auditor and viewer need the advanced RBAC licence")
	}
}
