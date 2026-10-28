package githubauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newNoEmailGitHub fakes a GitHub account that releases no email at all.
func newNoEmailGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 7, Login: "noemail"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// userCountingTenancy counts CreateUser/AddMembership calls.
type userCountingTenancy struct {
	fakeTenancy
	created, memberships int
}

func (s *userCountingTenancy) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	s.created++
	return tenancy.User{ID: "u", OrganizationID: organizationID, Email: email}, nil
}

func (s *userCountingTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	s.memberships++
	return tenancy.Membership{}, nil
}

func TestCallbackHandler_NoVerifiedEmailIsRefused(t *testing.T) {
	for name, cfg := range map[string]Config{
		"default tenant": {DefaultTenantID: "default-tenant"},
		"self signup":    {AllowSignup: true},
	} {
		t.Run(name, func(t *testing.T) {
			github := newNoEmailGitHub(t)
			ts := &userCountingTenancy{}
			cfg.ClientID, cfg.ClientSecret = "id", "secret"
			cfg.SessionMaxLifetime, cfg.SessionIdleTimeout = time.Hour, time.Hour
			h := &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Sessions: fakeSessions{}, Config: cfg}
			h.httpClient = githubTestClient(github.URL)

			rec := doCallback(t, h)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
			}
			if ts.created != 0 || ts.memberships != 0 {
				t.Fatalf("created %d users and %d memberships, want none", ts.created, ts.memberships)
			}
		})
	}
}

func TestCompleteOnboarding_RefusesEmptyEmail(t *testing.T) {
	ts := &signupTenancy{}
	orgs := &signupOrg{}
	h := &Handler{Store: fakeStore{}, Tenancy: ts, Org: orgs, Config: Config{AllowSignup: true}}

	_, _, err := h.CompleteOnboarding(context.Background(), OnboardingToken{Subject: "7", Login: "noemail"}, "Acme", "Prod")
	if !errors.Is(err, ErrEmailRequired) {
		t.Fatalf("err = %v, want ErrEmailRequired", err)
	}
	if orgs.createdName != "" || ts.provisioned.Name != "" || ts.createdUser.ID != "" {
		t.Fatalf("organization %q / user %q created despite the refusal", orgs.createdName, ts.createdUser.ID)
	}
}

// seatTenancy is a tenancy.Store that also implements tenancy.MemberStore,
// recording the AddMember params and optionally failing with a seat limit.
type seatTenancy struct {
	fakeTenancy
	got    tenancy.AddMemberParams
	called bool
}

func (s *seatTenancy) AddMember(ctx context.Context, p tenancy.AddMemberParams) (tenancy.User, error) {
	s.called, s.got = true, p
	if p.MaxMembers > 0 {
		return tenancy.User{}, &tenancy.SeatLimitError{Limit: p.MaxMembers, Used: p.MaxMembers}
	}
	return tenancy.User{ID: "u", OrganizationID: p.OrganizationID, Email: p.Email}, nil
}
func (s *seatTenancy) ListMembers(ctx context.Context, tenantID string, filter tenancy.MemberListFilter) (tenancy.MemberPage, error) {
	return tenancy.MemberPage{}, nil
}
func (s *seatTenancy) ChangeMemberRole(ctx context.Context, tenantID, userID string, role tenancy.Role) (tenancy.RoleChange, error) {
	return tenancy.RoleChange{}, nil
}
func (s *seatTenancy) RemoveMember(ctx context.Context, tenantID, userID string) (tenancy.MemberRemoval, error) {
	return tenancy.MemberRemoval{}, nil
}
func (s *seatTenancy) RemoveMemberKeepingOrgRoles(ctx context.Context, tenantID, userID string) (tenancy.MemberRemoval, error) {
	return tenancy.MemberRemoval{}, nil
}
func (s *seatTenancy) CountSeats(ctx context.Context, organizationID string) (int, int, error) {
	return 0, 0, nil
}
func (s *seatTenancy) CreateInviteWithinLimit(ctx context.Context, organizationID, tenantID, githubLogin string, role tenancy.Role, invitedBy string, maxMembers int, opts ...tenancy.InviteOption) (tenancy.Invite, error) {
	return tenancy.Invite{}, nil
}

var _ tenancy.MemberStore = (*seatTenancy)(nil)

// seatLimit is a license that sets the member limit.
type seatLimit int

func (s seatLimit) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{MaxMembers: int(s)}, nil
}

func (seatLimit) HasFeature(context.Context, string, entitlement.Feature) (bool, error) {
	return false, nil
}

func TestProvisionIntoDefaultTenant_EnforcesSeatLimit(t *testing.T) {
	ts := &seatTenancy{}
	h := &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Entitlement: seatLimit(3), Config: Config{DefaultTenantID: "default-tenant", DefaultRole: tenancy.RolePublisher}}

	_, _, err := h.provisionIntoDefaultTenant(context.Background(), "42", "person@example.com", Profile{Login: "octocat"})
	var seatErr *tenancy.SeatLimitError
	if !errors.As(err, &seatErr) {
		t.Fatalf("err = %v, want *tenancy.SeatLimitError", err)
	}
	if ts.got.MaxMembers != 3 || ts.got.Email != "person@example.com" || ts.got.TenantID != "default-tenant" {
		t.Fatalf("AddMember params = %+v, want limit 3 for the default tenant", ts.got)
	}
}

func TestProvisionIntoDefaultTenant_UnlimitedOrg(t *testing.T) {
	ts := &seatTenancy{}
	h := &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Entitlement: seatLimit(0), Config: Config{DefaultTenantID: "default-tenant", DefaultRole: tenancy.RolePublisher}}
	if _, _, err := h.provisionIntoDefaultTenant(context.Background(), "42", "person@example.com", Profile{}); err != nil {
		t.Fatalf("err = %v, want success when the organization has no limit", err)
	}
}

// The invite is consumed before the join, so it no longer holds a seat and
// the join claims one against the limit.
func TestProvisionFromInvite_ChecksSeatAfterConsuming(t *testing.T) {
	ts := &seatTenancy{}
	h := &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Entitlement: seatLimit(3)}
	invite := tenancy.Invite{ID: "i1", TenantID: "t", Role: tenancy.RolePublisher}

	_, _, err := h.provisionFromInvite(context.Background(), "42", "person@example.com", Profile{}, invite)
	var seatErr *tenancy.SeatLimitError
	if !errors.As(err, &seatErr) {
		t.Fatalf("err = %v, want *tenancy.SeatLimitError", err)
	}
	if !ts.called || ts.got.MaxMembers != 3 {
		t.Fatalf("AddMember called=%v params=%+v, want a call with the seat limit", ts.called, ts.got)
	}

	ts = &seatTenancy{}
	h = &Handler{Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Entitlement: seatLimit(0)}
	if _, _, err := h.provisionFromInvite(context.Background(), "42", "person@example.com", Profile{}, invite); err != nil {
		t.Fatalf("err = %v, want success when the organization has no limit", err)
	}
}

func TestHasVerifiedEmail(t *testing.T) {
	h := &Handler{Store: &identityByUserStore{ids: map[string]bool{"gh-user": true}}}
	if ok, err := h.HasVerifiedEmail(context.Background(), "gh-user"); err != nil || !ok {
		t.Fatalf("github user: ok=%v err=%v, want true", ok, err)
	}
	if ok, err := h.HasVerifiedEmail(context.Background(), "sso-user"); err != nil || ok {
		t.Fatalf("non-github user: ok=%v err=%v, want false", ok, err)
	}
	var nilHandler *Handler
	if ok, _ := nilHandler.HasVerifiedEmail(context.Background(), "gh-user"); ok {
		t.Fatal("nil handler must not report verified")
	}
}

type identityByUserStore struct {
	fakeStore
	ids map[string]bool
}

func (s *identityByUserStore) GetIdentityByUserID(ctx context.Context, userID string) (Identity, error) {
	if s.ids[userID] {
		return Identity{TenancyUserID: userID}, nil
	}
	return Identity{}, ErrNotFound
}

func TestJoinTenant_RefusesEmptyEmail(t *testing.T) {
	h := &Handler{Tenancy: &userCountingTenancy{}}
	_, err := h.joinTenant(context.Background(), tenancy.Tenant{ID: "t", OrganizationID: "o"}, "", tenancy.RolePublisher, true)
	if !errors.Is(err, ErrEmailRequired) || !strings.Contains(err.Error(), "verified email") {
		t.Fatalf("err = %v, want ErrEmailRequired", err)
	}
}
