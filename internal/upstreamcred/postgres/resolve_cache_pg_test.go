package postgres_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

func countResolveReads(e env) *loadtest.Counter {
	n := new(loadtest.Counter)
	e.db.AddQueryHook(resolveReads{n})
	return n
}

func resolveSecret(t *testing.T, s *upstreamcredpg.Store, tenantID, id string) string {
	t.Helper()
	r, err := s.Resolve(context.Background(), tenantID, id)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return r.Secret
}

func TestResolveCachedHitDoesNoRead(t *testing.T) {
	e := setup(t)
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "hit")
	reads := countResolveReads(e)

	for range 3 {
		if got := resolveSecret(t, e.cred, tenantID, c.ID); got != "s3cret-hit" {
			t.Fatalf("Secret = %q", got)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("three resolutions read %d rows, want 1", n)
	}

	uncached := upstreamcredpg.New(e.db, upstreamcredpg.WithResolveTTL(0))
	reads.Reset()
	resolveSecret(t, uncached, tenantID, c.ID)
	resolveSecret(t, uncached, tenantID, c.ID)
	if n := reads.Load(); n != 2 {
		t.Fatalf("with the cache off, two resolutions read %d rows, want 2", n)
	}
}

// An edit made through the store is seen by its next Resolve, cache warm.
func TestResolveSeesLocalEdits(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "edited")
	resolveSecret(t, e.cred, tenantID, c.ID)

	rotated := "rotated"
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Secret: &rotated}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if got := resolveSecret(t, e.cred, tenantID, c.ID); got != rotated {
		t.Fatalf("after rotation Secret = %q, want %q", got, rotated)
	}

	basic, user := upstreamcred.SchemeBasic, "deploy"
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Scheme: &basic, Username: &user}); err != nil {
		t.Fatalf("edit: %v", err)
	}
	if r, err := e.cred.Resolve(ctx, tenantID, c.ID); err != nil || r.Scheme != basic || r.Username != user {
		t.Fatalf("after edit Resolve = %+v, %v", r.Credential, err)
	}

	narrower := []string{testUpstream + "/npm"}
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &narrower}); err != nil {
		t.Fatalf("narrow: %v", err)
	}
	if r, err := e.cred.Resolve(ctx, tenantID, c.ID); err != nil || len(r.AllowedUpstreams) != 1 || r.AllowedUpstreams[0] != narrower[0] {
		t.Fatalf("after narrowing Resolve = %v, %v", r.AllowedUpstreams, err)
	}

	if err := e.cred.Delete(ctx, tenantID, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := e.cred.Resolve(ctx, tenantID, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Fatalf("after delete Resolve = %v, want ErrNotFound", err)
	}
}

// A row cached for one tenant is never served to another asking for the
// same id, and a miss is asked of the database every time.
func TestResolveCacheTenantIsolationAndMisses(t *testing.T) {
	e := setup(t)
	owner, other := e.tenant(t), e.tenant(t)
	c := e.create(t, owner, "owned")
	resolveSecret(t, e.cred, owner, c.ID)
	reads := countResolveReads(e)

	for range 2 {
		if _, err := e.cred.Resolve(context.Background(), other, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
			t.Fatalf("another tenant's Resolve = %v, want ErrNotFound", err)
		}
	}
	if n := reads.Load(); n != 2 {
		t.Fatalf("two misses read %d times, want 2", n)
	}
}

// gateResolveRead holds the first Resolve read, after the row was read,
// until release closes.
type gateResolveRead struct {
	armed   *atomic.Bool
	read    chan struct{}
	release chan struct{}
}

func (g gateResolveRead) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (g gateResolveRead) AfterQuery(ctx context.Context, e *bun.QueryEvent) {
	if strings.HasPrefix(e.Query, "SELECT") && strings.Contains(e.Query, "secret_ciphertext") && g.armed.CompareAndSwap(true, false) {
		close(g.read)
		<-g.release
	}
}

// A Resolve that read the row before a rotation on the same instance, and
// finishes after it, must not leave the old secret cached.
func TestResolveRacingRotationDoesNotCacheOldSecret(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "raced")
	gate := gateResolveRead{armed: new(atomic.Bool), read: make(chan struct{}), release: make(chan struct{})}
	gate.armed.Store(true)
	e.db.AddQueryHook(gate)

	stale := make(chan string, 1)
	go func() {
		r, err := e.cred.Resolve(ctx, tenantID, c.ID)
		if err != nil {
			t.Errorf("racing Resolve: %v", err)
		}
		stale <- r.Secret
	}()
	<-gate.read

	rotated := "rotated"
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Secret: &rotated}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if got := resolveSecret(t, e.cred, tenantID, c.ID); got != rotated {
		t.Fatalf("Resolve after the rotation = %q, want %q", got, rotated)
	}
	close(gate.release)
	if got := <-stale; got != "s3cret-raced" {
		t.Fatalf("racing Resolve = %q, want the old secret", got)
	}
	if got := resolveSecret(t, e.cred, tenantID, c.ID); got != rotated {
		t.Fatalf("Resolve after the racing one finished = %q, want %q", got, rotated)
	}
}
