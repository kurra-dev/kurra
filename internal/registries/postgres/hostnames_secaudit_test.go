package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The CNAME proof is stateless: it only asks whether the name points at the
// platform host of the registry being claimed on. These tests show what that
// leaves open: the platform label is claimable by anyone who creates the slug
// first, a purged tenant frees its labels, and released labels pile up.

func TestSecaudit_PlatformLabelIsFirstComeAndFreedByTenantPurge(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	victim, attacker := e.tenant(t), e.tenant(t)

	// The victim published a DNS record naming the platform host that its
	// hostname derives to, before it created anything in kurra.
	label := uniq("docker-victim-example")
	pre := hostMirror(attacker, ecosystem.Docker, label)
	pre.Slug = label
	got, err := e.store.Create(ctx, pre)
	if err != nil {
		t.Fatalf("attacker create with the derived slug: %v", err)
	}
	// The victim's own create now conflicts on the slug it derived.
	mine := hostMirror(victim, ecosystem.Docker, label)
	if _, err := e.store.Create(ctx, mine); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("victim with the derived slug: got %v, want ErrConflict", err)
	}
	t.Logf("platform host %s is held by the attacker's tenant", got.Hostname)

	// A tenant that is purged takes its platform hosts with it: the hosts are
	// free again, contrary to "the platform name is never reused".
	label2 := uniq("old")
	old, err := e.store.Create(ctx, hostMirror(victim, ecosystem.Docker, label2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(ctx, "DELETE FROM tenants WHERE id = ?", victim); err != nil {
		t.Skipf("tenant row cannot be deleted in isolation here: %v", err)
	}
	re, err := e.store.Create(ctx, hostMirror(attacker, ecosystem.Docker, label2))
	if err != nil {
		t.Fatalf("re-create of a purged tenant's slug: %v", err)
	}
	if re.Hostname != old.Hostname {
		t.Fatalf("hostname %q != %q", re.Hostname, old.Hostname)
	}
	t.Logf("platform host %s was reused by another tenant after the first tenant's purge", re.Hostname)
}

func TestSecaudit_ReleasedBaseDomainLabelsAreNotCounted(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatal(err)
	}
	// With a limit of 1 a tenant still reserves a new label under the base
	// domain every round: claim, move the primary on, release.
	prev := ""
	for i := 0; i < 6; i++ {
		host := uniq("squat") + "." + baseDomain
		if _, err := e.store.SetPrimaryHostname(ctx, tenantID, r.ID, host, 2); err != nil {
			t.Fatalf("round %d claim: %v", i, err)
		}
		if prev != "" {
			if _, err := e.store.ReleaseHostname(ctx, tenantID, prev); err != nil {
				t.Fatalf("round %d release: %v", i, err)
			}
		}
		prev = host
	}
	var n int
	if err := e.db.NewRaw("SELECT count(*) FROM registry_hostnames WHERE registry_id = ? AND released_at IS NOT NULL", r.ID).Scan(ctx, &n); err != nil {
		t.Fatal(err)
	}
	t.Logf("reserved (tombstoned) labels held by one registry with a limit of 2: %d", n)
	if n < 4 {
		t.Fatalf("expected tombstones to accumulate beyond the limit, got %d", n)
	}
}
