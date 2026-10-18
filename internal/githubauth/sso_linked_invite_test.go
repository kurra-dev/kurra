package githubauth

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ssoOrgTenancy has, in org2, a user for the caller's email that an IdP of
// org2 provisioned.
type ssoOrgTenancy struct{ *inviteTenancy }

func (t ssoOrgTenancy) GetUserByEmail(ctx context.Context, orgID, email string) (tenancy.User, error) {
	if orgID == "org2" {
		return tenancy.User{ID: "sso-user", OrganizationID: "org2", Email: email}, nil
	}
	return t.inviteTenancy.GetUserByEmail(ctx, orgID, email)
}

// Accepting another organization's invite never links the caller's GitHub
// identity to a user that organization's IdP signs in as: the IdP's owner
// chose the email that matched it.
func TestAcceptInviteForUser_RefusesAnSSOLinkedUser(t *testing.T) {
	h, store, tn := newInviteHandler()
	h.Tenancy = ssoOrgTenancy{tn}
	h.SSOLinked = func(_ context.Context, userID string) (bool, error) { return userID == "sso-user", nil }

	_, err := h.AcceptInviteForUser(context.Background(), "me", "inv-other")

	if !errors.Is(err, ErrEmailClaimed) {
		t.Fatalf("err = %v, want ErrEmailClaimed", err)
	}
	if len(store.created) != 0 || len(tn.consumed) != 0 {
		t.Fatalf("identities created = %+v, consumed = %v; want neither", store.created, tn.consumed)
	}
}
