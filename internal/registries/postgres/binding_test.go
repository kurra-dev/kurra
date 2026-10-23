package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

// boundCredential creates a credential of tenantID bound to allowed.
func (e env) boundCredential(t *testing.T, tenantID string, allowed ...string) upstreamcred.Credential {
	t.Helper()
	c, err := upstreamcredpg.New(e.db).Create(context.Background(), tenantID, upstreamcred.New{
		Name: uniq("cred"), Scheme: upstreamcred.SchemeBearer, Secret: "s", AllowedUpstreams: allowed,
	})
	if err != nil {
		t.Fatalf("create credential: %v", err)
	}
	return c
}

func credentialed(tenantID, slug, url, credentialID string) registries.Registry {
	r := mirror(tenantID, ecosystem.NPM, slug)
	r.UpstreamURL, r.UpstreamCredentialID = url, credentialID
	return r
}

func TestCreate_RefusesUnboundCredential(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.boundCredential(t, tenantID, "https://u.example.com/repo-a")

	for _, url := range []string{"https://evil.example.com/repo-a", "https://u.example.com/repo-b", "https://u.example.com/repo-a-evil"} {
		if _, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), url, c.ID)); !errors.Is(err, registries.ErrCredentialNotBound) {
			t.Errorf("Create(%s) = %v, want ErrCredentialNotBound", url, err)
		}
	}
	if _, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com/repo-a/team", c.ID)); err != nil {
		t.Errorf("Create below the binding: %v", err)
	}
}

func TestCreateWithinLimit_RefusesUnboundCredential(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.boundCredential(t, tenantID, "https://u.example.com")

	if _, err := e.store.CreateWithinLimit(ctx, credentialed(tenantID, uniq("m"), "https://evil.example.com", c.ID), 5); !errors.Is(err, registries.ErrCredentialNotBound) {
		t.Fatalf("CreateWithinLimit = %v, want ErrCredentialNotBound", err)
	}
	if n, _ := e.store.CountMirrors(ctx, tenantID); n != 0 {
		t.Fatalf("a refused create left %d mirrors", n)
	}
	if _, err := e.store.CreateWithinLimit(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com/x", c.ID), 5); err != nil {
		t.Fatalf("CreateWithinLimit within the binding: %v", err)
	}
}

func TestCreate_UnknownOrDeletedCredentialIsInvalid(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID, other := e.tenant(t), e.tenant(t)
	foreign := e.boundCredential(t, other, "https://u.example.com")

	if _, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com", foreign.ID)); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("another tenant's credential = %v, want ErrInvalid", err)
	}
	if _, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com", "00000000-0000-0000-0000-000000000000")); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("unknown credential = %v, want ErrInvalid", err)
	}
}

func TestUpdate_CredentialBinding(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.boundCredential(t, tenantID, "https://u.example.com/repo-a")
	narrow := e.boundCredential(t, tenantID, "https://other.example.com")

	plain, err := e.store.Create(ctx, credentialed(tenantID, uniq("p"), "https://u.example.com/repo-a", ""))
	if err != nil {
		t.Fatal(err)
	}
	// Attaching a credential bound elsewhere is refused.
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamCredentialID: &narrow.ID}); !errors.Is(err, registries.ErrCredentialNotBound) {
		t.Errorf("attach unbound = %v, want ErrCredentialNotBound", err)
	}
	// A bound one attaches.
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamCredentialID: &c.ID}); err != nil {
		t.Fatalf("attach bound: %v", err)
	}
	// Repointing outside the binding is refused, inside it works.
	bad := "https://evil.example.com/repo-a"
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamURL: &bad}); !errors.Is(err, registries.ErrCredentialNotBound) {
		t.Errorf("repoint outside = %v, want ErrCredentialNotBound", err)
	}
	good := "https://u.example.com/repo-a/team"
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamURL: &good}); err != nil {
		t.Errorf("repoint inside: %v", err)
	}
	got, _ := e.store.Get(ctx, tenantID, plain.ID)
	if got.UpstreamURL != good {
		t.Errorf("upstream = %s, want %s", got.UpstreamURL, good)
	}
	// A rename leaves the binding alone; detaching always works.
	name := "renamed"
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{DisplayName: &name}); err != nil {
		t.Errorf("rename: %v", err)
	}
	none := ""
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamCredentialID: &none}); err != nil {
		t.Errorf("detach: %v", err)
	}
	if _, err := e.store.Update(ctx, tenantID, plain.ID, registries.Update{UpstreamURL: &bad}); err != nil {
		t.Errorf("repoint a detached mirror: %v", err)
	}
}

func TestRestore_StillBound(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.boundCredential(t, tenantID, "https://u.example.com")
	r, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com/x", c.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Remove(ctx, tenantID, r.ID); err != nil {
		t.Fatal(err)
	}
	// Narrowing the credential below the removed registry is refused.
	narrower := []string{"https://u.example.com/y"}
	_, err = upstreamcredpg.New(e.db).Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &narrower})
	var inUse *upstreamcred.BindingInUseError
	if !errors.As(err, &inUse) || len(inUse.RegistryIDs) != 1 || inUse.RegistryIDs[0] != r.ID {
		t.Fatalf("narrowing below a removed registry = %v, want BindingInUseError(%s)", err, r.ID)
	}
	if _, err := e.store.Restore(ctx, tenantID, r.ID, time.Now()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

// A narrowing of a credential and a repoint of a registry that uses it,
// racing: exactly one wins, and the stored state always satisfies the
// binding.
func TestUpdateRaceWithCredentialRebind(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	creds := upstreamcredpg.New(e.db)

	for i := 0; i < 15; i++ {
		tenantID := e.tenant(t)
		c := e.boundCredential(t, tenantID, "https://u.example.com")
		r, err := e.store.Create(ctx, credentialed(tenantID, uniq("m"), "https://u.example.com/x", c.ID))
		if err != nil {
			t.Fatal(err)
		}

		narrower := []string{"https://u.example.com/x"}
		repoint := "https://u.example.com/y"
		var narrowErr, repointErr error
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, narrowErr = creds.Update(ctx, tenantID, c.ID, upstreamcred.Update{AllowedUpstreams: &narrower})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, repointErr = e.store.Update(ctx, tenantID, r.ID, registries.Update{UpstreamURL: &repoint})
		}()
		close(start)
		wg.Wait()

		if (narrowErr == nil) == (repointErr == nil) {
			t.Fatalf("iteration %d: narrow=%v repoint=%v, want exactly one to win", i, narrowErr, repointErr)
		}
		gotCred, _ := creds.Get(ctx, tenantID, c.ID)
		gotReg, _ := e.store.Get(ctx, tenantID, r.ID)
		if !upstreamcred.BoundTo(gotCred.AllowedUpstreams, gotReg.UpstreamURL) {
			t.Fatalf("iteration %d: registry %s is outside the credential's %v", i, gotReg.UpstreamURL, gotCred.AllowedUpstreams)
		}
	}
}
