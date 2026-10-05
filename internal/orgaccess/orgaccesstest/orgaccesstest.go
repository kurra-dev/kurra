// Package orgaccesstest provides an in-memory organization membership
// reader for tests of org-scoped routes.
package orgaccesstest

import (
	"context"

	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Reader maps userID+"/"+organizationID to the role held there.
type Reader map[string]tenancy.OrgRole

func (r Reader) GetMembership(_ context.Context, userID, organizationID string) (orgaccess.Membership, error) {
	role, ok := r[userID+"/"+organizationID]
	if !ok {
		return orgaccess.Membership{}, orgaccess.ErrNotFound
	}
	return orgaccess.Membership{UserID: userID, OrganizationID: organizationID, Role: role}, nil
}

// Owner returns a checker under which userID owns organizationID and
// nobody holds anything else.
func Owner(organizationID, userID string) *orgaccess.Checker {
	return &orgaccess.Checker{Store: Reader{userID + "/" + organizationID: tenancy.OrgRoleOwner}}
}
