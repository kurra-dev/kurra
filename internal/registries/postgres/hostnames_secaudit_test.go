package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// A released label under the base domain stays reserved to its tenant, and does
// not count towards a registry's hostname limit, so released labels pile up.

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
