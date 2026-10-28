package githubauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// inviteStore is a Store whose one linked identity belongs to user "me" in
// organization "org1".
type inviteStore struct {
	fakeStore
	identity  *Identity
	created   []Identity
	extra     []Identity
	createErr error
}

func (s *inviteStore) GetIdentityByUserID(_ context.Context, userID string) (Identity, error) {
	if s.identity != nil && userID == s.identity.TenancyUserID {
		return *s.identity, nil
	}
	return Identity{}, ErrNotFound
}

func (s *inviteStore) ListIdentitiesBySubject(context.Context, string) ([]Identity, error) {
	out := append([]Identity{}, s.extra...)
	return append(out, s.created...), nil
}

func (s *inviteStore) CreateIdentity(_ context.Context, subject, userID, orgID string, p Profile) (Identity, error) {
	if s.createErr != nil {
		return Identity{}, s.createErr
	}
	id := Identity{ExternalSubject: subject, TenancyUserID: userID, OrganizationID: orgID, ExternalLogin: p.Login}
	s.created = append(s.created, id)
	return id, nil
}

// inviteTenancy lists two tenants' invites for "octo": one in the caller's
// own organization (t-own, org1) and one in another (t-other, org2).
type inviteTenancy struct {
	fakeTenancy
	invites  []tenancy.Invite
	member   map[string]bool // userID+"/"+tenantID
	consumed []string
	revoked  []string
	joined   []string // tenantID of each AddMembership
	restored []string
	// consumeErr, when set, is what ConsumeInvite returns: the invite was
	// revoked, withdrawn or expired by the time the accept reached it.
	consumeErr error
}

func (t *inviteTenancy) AddMembership(_ context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	t.joined = append(t.joined, tenantID)
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}

func (t *inviteTenancy) RestoreInvite(_ context.Context, id string) error {
	t.restored = append(t.restored, id)
	return nil
}

func (t *inviteTenancy) ListPendingInvitesByLogin(context.Context, string) ([]tenancy.Invite, error) {
	return t.invites, nil
}

func (inviteTenancy) GetTenant(_ context.Context, id string) (tenancy.Tenant, error) {
	switch id {
	case "t-own":
		return tenancy.Tenant{ID: id, Name: "Own", OrganizationID: "org1"}, nil
	case "t-other":
		return tenancy.Tenant{ID: id, Name: "Other", OrganizationID: "org2"}, nil
	}
	return tenancy.Tenant{}, tenancy.ErrNotFound
}

func (inviteTenancy) GetUser(_ context.Context, id string) (tenancy.User, error) {
	return tenancy.User{ID: id, OrganizationID: "org1", Email: "me@example.com"}, nil
}

func (inviteTenancy) GetUserByEmail(_ context.Context, orgID, _ string) (tenancy.User, error) {
	if orgID == "org1" {
		return tenancy.User{ID: "me", OrganizationID: "org1", Email: "me@example.com"}, nil
	}
	return tenancy.User{}, tenancy.ErrNotFound
}

func (t *inviteTenancy) GetMembership(_ context.Context, userID, tenantID string) (tenancy.Membership, error) {
	if t.member[userID+"/"+tenantID] {
		return tenancy.Membership{UserID: userID, TenantID: tenantID}, nil
	}
	return tenancy.Membership{}, tenancy.ErrNotFound
}

func (t *inviteTenancy) ConsumeInvite(_ context.Context, id string) error {
	if t.consumeErr != nil {
		return t.consumeErr
	}
	t.consumed = append(t.consumed, id)
	return nil
}

func (t *inviteTenancy) RevokeInvite(_ context.Context, tenantID, id string) error {
	t.revoked = append(t.revoked, tenantID+"/"+id)
	return nil
}

type namedOrg struct{ fakeOrg }

func (namedOrg) GetOrganization(_ context.Context, id string) (org.Organization, error) {
	return org.Organization{ID: id, Name: "Org " + id}, nil
}

func newInviteHandler() (*Handler, *inviteStore, *inviteTenancy) {
	store := &inviteStore{identity: &Identity{ExternalSubject: "42", ExternalLogin: "octo", TenancyUserID: "me", OrganizationID: "org1"}}
	tn := &inviteTenancy{
		member: map[string]bool{},
		invites: []tenancy.Invite{
			{ID: "inv-own", TenantID: "t-own", GitHubLogin: "octo", GitHubUserID: "42", Role: tenancy.RoleAdmin, ExpiresAt: time.Now().Add(time.Hour)},
			{ID: "inv-other", TenantID: "t-other", GitHubLogin: "octo", GitHubUserID: "42", Role: tenancy.RoleAdmin, ExpiresAt: time.Now().Add(time.Hour)},
		},
	}
	return &Handler{Store: store, Tenancy: tn, Org: namedOrg{}}, store, tn
}

func TestInvitesForUser(t *testing.T) {
	ctx := context.Background()

	// Invites were made for the account with id 42. Another account that now
	// has the login "octo" (a rename or deletion freed it) is not offered them.
	t.Run("an account that merely holds the login is offered nothing", func(t *testing.T) {
		h, store, _ := newInviteHandler()
		store.identity.ExternalSubject = "99"
		got, err := h.InvitesForUser(ctx, "me")
		if err != nil || len(got) != 0 {
			t.Fatalf("offers = %+v, %v; want none", got, err)
		}
		if _, err := h.AcceptInviteForUser(ctx, "me", "inv-own"); !errors.Is(err, ErrInviteNotFound) {
			t.Fatalf("AcceptInviteForUser by that account: %v, want ErrInviteNotFound", err)
		}
	})

	t.Run("an invite that recorded no id is offered to no one", func(t *testing.T) {
		h, _, tn := newInviteHandler()
		for i := range tn.invites {
			tn.invites[i].GitHubUserID = ""
		}
		if got, err := h.InvitesForUser(ctx, "me"); err != nil || len(got) != 0 {
			t.Fatalf("offers = %+v, %v; want none", got, err)
		}
	})

	t.Run("lists offers with tenant and organization names", func(t *testing.T) {
		h, _, _ := newInviteHandler()
		got, err := h.InvitesForUser(ctx, "me")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[1].Tenant.Name != "Other" || got[1].OrganizationName != "Org org2" {
			t.Fatalf("offers = %+v", got)
		}
	})

	t.Run("skips a tenant the caller already belongs to", func(t *testing.T) {
		h, _, tn := newInviteHandler()
		tn.member["me/t-own"] = true
		got, err := h.InvitesForUser(ctx, "me")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Invite.ID != "inv-other" {
			t.Fatalf("offers = %+v", got)
		}
	})

	t.Run("no GitHub identity means no offers", func(t *testing.T) {
		h, store, _ := newInviteHandler()
		store.identity = nil
		got, err := h.InvitesForUser(ctx, "me")
		if err != nil || len(got) != 0 {
			t.Fatalf("offers = %+v, err = %v", got, err)
		}
	})

	t.Run("a store that cannot list by login means no offers", func(t *testing.T) {
		h, _, _ := newInviteHandler()
		h.Tenancy = fakeTenancy{}
		got, err := h.InvitesForUser(ctx, "me")
		if err != nil || len(got) != 0 {
			t.Fatalf("offers = %+v, err = %v", got, err)
		}
	})
}

func TestAcceptInviteForUser(t *testing.T) {
	ctx := context.Background()

	t.Run("another organization links the identity and consumes the invite", func(t *testing.T) {
		h, store, tn := newInviteHandler()
		offer, err := h.AcceptInviteForUser(ctx, "me", "inv-other")
		if err != nil {
			t.Fatal(err)
		}
		if offer.Tenant.ID != "t-other" {
			t.Fatalf("tenant = %q", offer.Tenant.ID)
		}
		if len(store.created) != 1 || store.created[0].OrganizationID != "org2" || store.created[0].ExternalSubject != "42" {
			t.Fatalf("identities created = %+v", store.created)
		}
		if len(tn.consumed) != 1 || tn.consumed[0] != "inv-other" {
			t.Fatalf("consumed = %v", tn.consumed)
		}
	})

	t.Run("an identity already linked in that organization is not duplicated", func(t *testing.T) {
		h, store, _ := newInviteHandler()
		store.extra = []Identity{{ExternalSubject: "42", OrganizationID: "org2"}}
		if _, err := h.AcceptInviteForUser(ctx, "me", "inv-other"); err != nil {
			t.Fatal(err)
		}
		if len(store.created) != 0 {
			t.Fatalf("identities created = %+v, want none", store.created)
		}
	})

	t.Run("the caller's own organization needs no new identity", func(t *testing.T) {
		h, store, tn := newInviteHandler()
		if _, err := h.AcceptInviteForUser(ctx, "me", "inv-own"); err != nil {
			t.Fatal(err)
		}
		if len(tn.consumed) != 1 || tn.consumed[0] != "inv-own" {
			t.Fatalf("consumed = %v", tn.consumed)
		}
		if len(store.created) != 0 {
			t.Fatalf("identities created = %+v, want none", store.created)
		}
	})

	t.Run("an invite revoked before the consume joins no one", func(t *testing.T) {
		h, store, tn := newInviteHandler()
		tn.consumeErr = tenancy.ErrNotFound
		if _, err := h.AcceptInviteForUser(ctx, "me", "inv-other"); !errors.Is(err, ErrInviteNotFound) {
			t.Fatalf("err = %v, want ErrInviteNotFound", err)
		}
		if len(tn.joined) != 0 || len(store.created) != 0 {
			t.Fatalf("joined = %v, identities = %+v, want neither", tn.joined, store.created)
		}
		if len(tn.restored) != 0 {
			t.Fatalf("restored = %v, want none: the invite was never ours", tn.restored)
		}
	})

	t.Run("a failure after the consume hands the invite back", func(t *testing.T) {
		h, store, tn := newInviteHandler()
		store.createErr = errors.New("db down")
		if _, err := h.AcceptInviteForUser(ctx, "me", "inv-other"); !errors.Is(err, store.createErr) {
			t.Fatalf("err = %v, want the identity failure", err)
		}
		if len(tn.restored) != 1 || tn.restored[0] != "inv-other" {
			t.Fatalf("restored = %v, want [inv-other]", tn.restored)
		}
	})

	t.Run("an invite that is not on offer is not found", func(t *testing.T) {
		h, _, tn := newInviteHandler()
		if _, err := h.AcceptInviteForUser(ctx, "me", "someone-elses"); !errors.Is(err, ErrInviteNotFound) {
			t.Fatalf("err = %v, want ErrInviteNotFound", err)
		}
		if len(tn.consumed) != 0 {
			t.Fatalf("consumed = %v, want none", tn.consumed)
		}
	})
}

func TestDeclineInviteForUser(t *testing.T) {
	ctx := context.Background()

	h, _, tn := newInviteHandler()
	if _, err := h.DeclineInviteForUser(ctx, "me", "inv-other"); err != nil {
		t.Fatal(err)
	}
	if len(tn.revoked) != 1 || tn.revoked[0] != "t-other/inv-other" {
		t.Fatalf("revoked = %v", tn.revoked)
	}
	if _, err := h.DeclineInviteForUser(ctx, "me", "nope"); !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("err = %v, want ErrInviteNotFound", err)
	}
}
