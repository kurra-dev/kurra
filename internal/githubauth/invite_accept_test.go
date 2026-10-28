package githubauth

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// gateTenancy holds one invite that is live until consumed or revoked.
// beforeConsume runs when the accept first reads the tenant, ahead of its
// consume: where an admin's revoke lands in the race.
type gateTenancy struct {
	fakeTenancy
	mu            sync.Mutex
	live          bool
	joined        int
	restored      int
	beforeConsume func()
}

func (t *gateTenancy) GetTenant(ctx context.Context, id string) (tenancy.Tenant, error) {
	if t.beforeConsume != nil {
		t.beforeConsume()
	}
	return t.fakeTenancy.GetTenant(ctx, id)
}

func (t *gateTenancy) revoke() {
	t.mu.Lock()
	t.live = false
	t.mu.Unlock()
}

func (t *gateTenancy) ConsumeInvite(context.Context, string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.live {
		return tenancy.ErrNotFound
	}
	t.live = false
	return nil
}

func (t *gateTenancy) RestoreInvite(context.Context, string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.live = true
	t.restored++
	return nil
}

func (t *gateTenancy) AddMembership(_ context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	t.mu.Lock()
	t.joined++
	t.mu.Unlock()
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}

// countingStore counts the identities created.
type countingStore struct {
	fakeStore
	mu        sync.Mutex
	created   int
	createErr error
}

func (s *countingStore) CreateIdentity(ctx context.Context, subject, userID, orgID string, p Profile) (Identity, error) {
	if s.createErr != nil {
		return Identity{}, s.createErr
	}
	s.mu.Lock()
	s.created++
	s.mu.Unlock()
	return s.fakeStore.CreateIdentity(ctx, subject, userID, orgID, p)
}

func newGateHandler() (*Handler, *gateTenancy, *countingStore) {
	tn := &gateTenancy{live: true}
	tn.invite = &tenancy.Invite{ID: "invite-1", TenantID: "invited-tenant", GitHubLogin: "octocat", GitHubUserID: "42", Role: tenancy.RoleAdmin}
	st := &countingStore{}
	return &Handler{Store: st, Tenancy: tn, Org: fakeOrg{}}, tn, st
}

var gateToken = OnboardingToken{Subject: "42", Email: "person@example.com", Login: "octocat"}

// An invite revoked while the accept is in flight must not leave a
// membership or a linked identity behind.
func TestAcceptInvite_RevokedMidAcceptJoinsNoOne(t *testing.T) {
	h, tn, st := newGateHandler()
	tn.beforeConsume = tn.revoke

	_, _, err := h.AcceptInvite(context.Background(), gateToken, "invite-1")
	if !errors.Is(err, ErrInviteNotFound) {
		t.Fatalf("err = %v, want ErrInviteNotFound", err)
	}
	if tn.joined != 0 || st.created != 0 {
		t.Fatalf("memberships = %d, identities = %d, want none", tn.joined, st.created)
	}
	if tn.restored != 0 {
		t.Fatalf("restored = %d, want 0: the invite was never ours", tn.restored)
	}
}

// A failure after the consume gives the invite back so it can be retried.
func TestAcceptInvite_FailureAfterConsumeRestoresInvite(t *testing.T) {
	h, tn, st := newGateHandler()
	st.createErr = errors.New("db down")

	if _, _, err := h.AcceptInvite(context.Background(), gateToken, "invite-1"); !errors.Is(err, st.createErr) {
		t.Fatalf("err = %v, want the identity failure", err)
	}
	if tn.restored != 1 || !tn.live {
		t.Fatalf("restored = %d, live = %v, want the invite handed back", tn.restored, tn.live)
	}
}

// Of several accepts of one invite, exactly one joins.
func TestAcceptInvite_ParallelAcceptsYieldOneJoin(t *testing.T) {
	h, tn, st := newGateHandler()

	const n = 20
	var wg sync.WaitGroup
	results := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := h.AcceptInvite(context.Background(), gateToken, "invite-1")
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	succeeded := 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, ErrInviteNotFound):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 || tn.joined != 1 || st.created != 1 {
		t.Fatalf("succeeded = %d, memberships = %d, identities = %d, want 1 each", succeeded, tn.joined, st.created)
	}
}
