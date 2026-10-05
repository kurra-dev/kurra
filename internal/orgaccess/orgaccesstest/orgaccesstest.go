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

// Owner returns a reader under which userID owns organizationID and
// nobody holds anything else.
func Owner(organizationID, userID string) Reader {
	return Role(organizationID, userID, tenancy.OrgRoleOwner)
}

// Role returns a reader under which userID holds role in organizationID
// and nobody holds anything else.
func Role(organizationID, userID string, role tenancy.OrgRole) Reader {
	return Reader{userID + "/" + organizationID: role}
}
