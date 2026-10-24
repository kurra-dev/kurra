package db

import (
	"io/fs"
	"strings"
	"testing"
)

// The migrator keys an applied migration by its version number alone, so
// two migrations sharing a version make whichever runs second look already
// applied and its changes are silently skipped. An up and a down file share a
// version legitimately; two different files in the same direction do not.
func TestMigrationVersionsAreUnique(t *testing.T) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	seen := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		version, rest, ok := strings.Cut(name, "_")
		if !ok || version == "" {
			t.Errorf("%s: no version prefix", name)
			continue
		}
		dir := "up"
		if strings.HasSuffix(rest, ".down.sql") {
			dir = "down"
		}
		key := version + "/" + dir
		if prev, dup := seen[key]; dup {
			t.Errorf("version %s is used by both %s and %s", version, prev, name)
		}
		seen[key] = name
	}
}
