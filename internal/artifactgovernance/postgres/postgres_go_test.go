package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

func goArt(name, version string) registry.Artifact {
	return registry.Artifact{Ecosystem: "go", Name: name, Version: version}
}

// rawDB is a second connection to the migrated test database, for seeding
// rows the store would not write.
func rawDB(t *testing.T) *bun.DB {
	t.Helper()
	database, err := db.Connect(context.Background(), os.Getenv("KURRA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// The gate looks an override up by the artifact's name as the Go mirror
// carries it. A block set on the module's real path applies whichever
// spelling the gate holds.
func TestGoOverrideMatchesEitherSpelling(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "go", Name: "github.com/Azure/x", Decision: policy.Block, Reason: "bad module",
	}); err != nil {
		t.Fatalf("SetOverride: %v", err)
	}
	for _, name := range []string{"github.com/Azure/x", "github.com/!azure/x"} {
		got, found, err := store.GetOverride(ctx, tenantID, goArt(name, "v1.0.0"))
		if err != nil {
			t.Fatal(err)
		}
		if !found || got.Decision != policy.Block {
			t.Errorf("block stored as github.com/Azure/x did not apply to %q: found=%v decision=%v", name, found, got.Decision)
		}
	}
}

// An override set by its escaped name is stored under the real one, and
// cleared by either.
func TestGoOverrideIsStoredCanonicalAndClearedByEitherSpelling(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	set, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{
		Ecosystem: "go", Name: "github.com/!azure/x", Version: "v1.0.0-!r!c1", Decision: policy.Block,
	})
	if err != nil {
		t.Fatal(err)
	}
	if set.Name != "github.com/Azure/x" || set.Version != "v1.0.0-RC1" {
		t.Fatalf("stored as %q %q, want the module's own spelling", set.Name, set.Version)
	}
	rows, err := store.ListOverrides(ctx, tenantID)
	if err != nil || len(rows) != 1 || rows[0].Name != "github.com/Azure/x" {
		t.Fatalf("ListOverrides = %+v, %v", rows, err)
	}
	// A version-scoped override matches the gate's version in either spelling.
	for _, v := range []string{"v1.0.0-RC1", "v1.0.0-!r!c1"} {
		if _, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/Azure/x", v)); err != nil || !found {
			t.Errorf("version %q: found=%v err=%v", v, found, err)
		}
	}
	if _, found, _ := store.GetOverride(ctx, tenantID, goArt("github.com/Azure/x", "v1.0.0-rc1")); found {
		t.Error("a different version matched")
	}
	if err := store.ClearOverride(ctx, tenantID, "go", "github.com/!azure/x", "v1.0.0-!r!c1"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.GetOverride(ctx, tenantID, goArt("github.com/Azure/x", "v1.0.0-RC1")); found {
		t.Error("clear by the escaped spelling left the override")
	}
}

// A row an older replica wrote under the escaped spelling still enforces,
// resolves deterministically against its canonical twin (the block wins), and
// is removed when the override is set or cleared.
func TestGoEscapedTwinRows(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()
	raw := rawDB(t)

	// Seed rows directly, as a replica without this change would.
	insert := func(name string, d policy.Decision) {
		t.Helper()
		_, err := raw.ExecContext(ctx,
			`INSERT INTO artifact_governance_overrides (tenant_id, ecosystem, name, decision, reason) VALUES (?, 'go', ?, ?, '')`,
			tenantID, name, d.String())
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("github.com/!twin/x", policy.Block)
	if got, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/Twin/x", "v1.0.0")); err != nil || !found || got.Decision != policy.Block {
		t.Fatalf("escaped row: found=%v decision=%v err=%v", found, got.Decision, err)
	}

	// Allow in one spelling, block in the other, in both directions.
	insert("github.com/!both/a", policy.Allow)
	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "go", Name: "github.com/Both/a", Decision: policy.Block}); err != nil {
		t.Fatal(err)
	}
	// The set removed the escaped twin.
	if got, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/!both/a", "v1.0.0")); err != nil || !found || got.Decision != policy.Block {
		t.Fatalf("after set: found=%v decision=%v err=%v", found, got.Decision, err)
	}
	var n int
	if err := raw.NewRaw(`SELECT count(*) FROM artifact_governance_overrides WHERE tenant_id = ? AND lower(name) = 'github.com/both/a'`, tenantID).Scan(ctx, &n); err != nil || n != 1 {
		t.Fatalf("rows for the module = %d, %v, want 1", n, err)
	}

	insert("github.com/!tie/z", policy.Allow)
	insert("github.com/Tie/z", policy.Block)
	for range 5 {
		if got, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/Tie/z", "v1.0.0")); err != nil || !found || got.Decision != policy.Block {
			t.Fatalf("tie: found=%v decision=%v err=%v, want the block", found, got.Decision, err)
		}
	}

	// Clear removes every spelling.
	insert("github.com/!clr/q", policy.Block)
	insert("github.com/Clr/q", policy.Block)
	if err := store.ClearOverride(ctx, tenantID, "go", "github.com/Clr/q", ""); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/Clr/q", "v1.0.0")); err != nil || found {
		t.Fatalf("after clear: found=%v err=%v", found, err)
	}
}

// Go paths differ by letter case: an allow exception is exact, but a block
// applies to every spelling of the path.
func TestGoCaseVariants(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "go", Name: "github.com/Case/a", Decision: policy.Block}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "go", Name: "github.com/case/b", Decision: policy.Allow}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"github.com/case/a", "github.com/!case/a", "github.com/CASE/a"} {
		if got, found, err := store.GetOverride(ctx, tenantID, goArt(name, "v1.0.0")); err != nil || !found || got.Decision != policy.Block {
			t.Errorf("block on github.com/Case/a did not apply to %q: found=%v decision=%v err=%v", name, found, got.Decision, err)
		}
	}
	if _, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/Case/b", "v1.0.0")); err != nil || found {
		t.Errorf("an allow on github.com/case/b exempted github.com/Case/b: found=%v err=%v", found, err)
	}
	if got, found, err := store.GetOverride(ctx, tenantID, goArt("github.com/case/b", "v1.0.0")); err != nil || !found || got.Decision != policy.Allow {
		t.Errorf("the allow on its own spelling: found=%v decision=%v err=%v", found, got.Decision, err)
	}
	// Other ecosystems are not folded.
	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "npm", Name: "Left-Pad", Decision: policy.Block}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.GetOverride(ctx, tenantID, registry.Artifact{Ecosystem: "npm", Name: "left-pad"}); found {
		t.Error("an npm override matched another letter case")
	}
}
