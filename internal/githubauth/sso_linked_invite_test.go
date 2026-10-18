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

// revokingSessions records which users' sessions were revoked.
type revokingSessions struct {
	fakeSessions
	revoked []string
}

func (s *revokingSessions) RevokeAllForUser(_ context.Context, userID string) error {
	s.revoked = append(s.revoked, userID)
	return nil
}

// tokenRevokingTenancy records which users' tokens were revoked.
type tokenRevokingTenancy struct {
	ssoOrgTenancy
	revoked []string
}

func (t *tokenRevokingTenancy) RevokeTokensOfUser(_ context.Context, userID string) (int, error) {
	t.revoked = append(t.revoked, userID)
	return 0, nil
}

// Whatever says whether the user is SSO-linked at the moment, linking a GitHub
// identity to an account that already existed ends every session and token it
// had: an IdP that asserted the email, or a connection since deleted, must
// not keep the account once the GitHub user claims it.
func TestAcceptInviteForUser_LinkingEndsTheAccountsPriorAccess(t *testing.T) {
	h, store, tn := newInviteHandler()
	tenancyStore := &tokenRevokingTenancy{ssoOrgTenancy: ssoOrgTenancy{tn}}
	h.Tenancy = tenancyStore
	sessions := &revokingSessions{}
	h.Sessions = sessions
	h.SSOLinked = func(context.Context, string) (bool, error) { return false, nil }

	if _, err := h.AcceptInviteForUser(context.Background(), "me", "inv-other"); err != nil {
		t.Fatal(err)
	}

	if len(store.created) != 1 || store.created[0].TenancyUserID != "sso-user" {
		t.Fatalf("identities created = %+v, want one on sso-user", store.created)
	}
	if len(sessions.revoked) != 1 || sessions.revoked[0] != "sso-user" || len(tenancyStore.revoked) != 1 || tenancyStore.revoked[0] != "sso-user" {
		t.Fatalf("sessions revoked %v, tokens revoked %v; want sso-user's before the link", sessions.revoked, tenancyStore.revoked)
	}
}
