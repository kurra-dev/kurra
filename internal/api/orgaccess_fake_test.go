package api

import (
	"context"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// testOrgOwner is the user id the org-scoped handler tests sign in as when
// they need the owner organization role.
const testOrgOwner = "org-owner-user"

// fakeOrgMemberships is an in-memory orgaccess.Store keyed by
// userID+"/"+orgID, with the same last-owner rules as the real store.
type fakeOrgMemberships struct {
	mu  sync.Mutex
	m   map[string]tenancy.OrgRole
	err error
}

func newFakeOrgMemberships() *fakeOrgMemberships {
	return &fakeOrgMemberships{m: map[string]tenancy.OrgRole{}}
}

// orgOwnerAccess returns a checker under which userID owns orgID.
func orgOwnerAccess(orgID, userID string) OrgAccessChecker {
	return orgRoleAccess(orgID, userID, tenancy.OrgRoleOwner)
}

// asOrgOwner makes principal the owner of its own organization under deps.
func asOrgOwner(deps Deps, principal auth.Principal) (Deps, auth.Principal) {
	principal.UserID = testOrgOwner
	deps.OrgAccess = orgOwnerAccess(principal.OrganizationID, testOrgOwner)
	return deps, principal
}

// signInAsOrgOwner makes the principal already on c the owner of its own
// organization, returning deps with the matching checker.
func signInAsOrgOwner(c *gin.Context, deps Deps) Deps {
	deps, p := asOrgOwner(deps, PrincipalFrom(c))
	c.Set(principalContextKey, p)
	return deps
}

// withOrgRole returns deps with a checker under which userID holds role in
// orgID.
func withOrgRole(deps Deps, orgID, userID string, role tenancy.OrgRole) Deps {
	deps.OrgAccess = orgRoleAccess(orgID, userID, role)
	return deps
}

// orgRoleAccess returns a checker under which userID holds role in orgID.
func orgRoleAccess(orgID, userID string, role tenancy.OrgRole) OrgAccessChecker {
	f := newFakeOrgMemberships()
	f.m[userID+"/"+orgID] = role
	return &orgaccess.Checker{Store: f}
}

func (f *fakeOrgMemberships) owners(orgID string) int {
	n := 0
	for k, r := range f.m {
		if strings.HasSuffix(k, "/"+orgID) && r == tenancy.OrgRoleOwner {
			n++
		}
	}
	return n
}

func (f *fakeOrgMemberships) GetMembership(_ context.Context, userID, orgID string) (orgaccess.Membership, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return orgaccess.Membership{}, f.err
	}
	r, ok := f.m[userID+"/"+orgID]
	if !ok {
		return orgaccess.Membership{}, orgaccess.ErrNotFound
	}
	return orgaccess.Membership{UserID: userID, OrganizationID: orgID, Role: r}, nil
}

func (f *fakeOrgMemberships) ListMemberships(_ context.Context, orgID string) ([]orgaccess.Membership, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []orgaccess.Membership{}
	for k, r := range f.m {
		if u, ok := strings.CutSuffix(k, "/"+orgID); ok {
			out = append(out, orgaccess.Membership{UserID: u, OrganizationID: orgID, Role: r})
		}
	}
	return out, nil
}

func (f *fakeOrgMemberships) GrantOrgRole(_ context.Context, userID, orgID string, role tenancy.OrgRole) (orgaccess.Membership, tenancy.OrgRole, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev := f.m[userID+"/"+orgID]
	if prev == tenancy.OrgRoleOwner && role != tenancy.OrgRoleOwner && f.owners(orgID) <= 1 {
		return orgaccess.Membership{}, "", orgaccess.ErrLastOwner
	}
	f.m[userID+"/"+orgID] = role
	return orgaccess.Membership{UserID: userID, OrganizationID: orgID, Role: role}, prev, nil
}

func (f *fakeOrgMemberships) GrantFirstOwner(_ context.Context, userID, orgID string) (orgaccess.Membership, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owners(orgID) > 0 {
		return orgaccess.Membership{}, orgaccess.ErrOwnerExists
	}
	f.m[userID+"/"+orgID] = tenancy.OrgRoleOwner
	return orgaccess.Membership{UserID: userID, OrganizationID: orgID, Role: tenancy.OrgRoleOwner}, nil
}

func (f *fakeOrgMemberships) RemoveMembership(_ context.Context, userID, orgID string) (tenancy.OrgRole, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.m[userID+"/"+orgID]
	if !ok {
		return "", orgaccess.ErrNotFound
	}
	if r == tenancy.OrgRoleOwner && f.owners(orgID) <= 1 {
		return "", orgaccess.ErrLastOwner
	}
	delete(f.m, userID+"/"+orgID)
	return r, nil
}
