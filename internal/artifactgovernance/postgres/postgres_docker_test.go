package postgres_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

func dockerArt(name string) registry.Artifact {
	return registry.Artifact{Ecosystem: "docker", Name: name}
}

// An override typed as "alpine" is stored as, and matches the gate's name for,
// the Docker Hub official image "library/alpine".
func TestDockerOfficialImageOverrideMatchesTheLibraryName(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	set, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "docker", Name: "alpine", Decision: policy.Block})
	if err != nil {
		t.Fatal(err)
	}
	if set.Name != "library/alpine" {
		t.Fatalf("stored as %q, want library/alpine", set.Name)
	}
	for _, name := range []string{"library/alpine", "alpine"} {
		if got, found, err := store.GetOverride(ctx, tenantID, dockerArt(name)); err != nil || !found || got.Decision != policy.Block {
			t.Errorf("block on alpine did not apply to %q: found=%v decision=%v err=%v", name, found, got.Decision, err)
		}
	}
	if _, found, _ := store.GetOverride(ctx, tenantID, dockerArt("team/alpine")); found {
		t.Error("the override matched another namespace's alpine")
	}
	if err := store.ClearOverride(ctx, tenantID, "docker", "alpine", ""); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.GetOverride(ctx, tenantID, dockerArt("library/alpine")); found {
		t.Error("clear by the short name left the override")
	}
}

// A row written before names were canonical, under the short name, still
// enforces, and setting the override replaces it.
func TestDockerShortNameRowStillEnforcesAndIsReplaced(t *testing.T) {
	store, tenantID := connectAndMigrate(t)
	ctx := context.Background()

	_, err := rawDB(t).ExecContext(ctx,
		`INSERT INTO artifact_governance_overrides (tenant_id, ecosystem, name, decision, reason) VALUES (?, 'docker', 'busybox', 'block', '')`, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if got, found, err := store.GetOverride(ctx, tenantID, dockerArt("library/busybox")); err != nil || !found || got.Decision != policy.Block {
		t.Fatalf("short-name row: found=%v decision=%v err=%v", found, got.Decision, err)
	}

	if _, err := store.SetOverride(ctx, tenantID, artifactgovernance.Override{Ecosystem: "docker", Name: "busybox", Decision: policy.Allow}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListOverrides(ctx, tenantID)
	if err != nil || len(rows) != 1 || rows[0].Name != "library/busybox" || rows[0].Decision != policy.Allow {
		t.Fatalf("ListOverrides = %+v, %v, want one library/busybox allow", rows, err)
	}
}
