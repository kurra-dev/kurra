package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// The migration rewrites a Go module's escaped catalog and blocked-artifact
// names to the module's own spelling, keeps one row where both spellings
// exist, leaves a name that is not a valid escaping alone, and can run again.
func TestGoCanonicalNamesMigration(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	up, err := os.ReadFile("migrations/20261020090100_go_canonical_names.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatal(err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	cached := func(key, eco, name, version string) {
		exec(`INSERT INTO cached_artifacts (tenant_id, storage_key, ecosystem, name, version, path, size_bytes, sha256, sha1, sri)
		      VALUES (?, ?, ?, ?, ?, 'zip', 1, '', '', '')`, tenant.ID, tenant.ID+"/"+key, eco, name, version)
	}
	blocked := func(name, version string) {
		exec(`INSERT INTO blocked_artifacts (tenant_id, ecosystem, name, version, path, gate)
		      VALUES (?, 'go', ?, ?, 'zip', 'governance')`, tenant.ID, name, version)
	}
	cached("k/escaped", "go", "github.com/!azure/x", "v1.0.0-!r!c1")
	cached("k/hosted", "go-published", "github.com/!azure/y", "v1.0.0")
	cached("k/query", "go", "github.com/foo/bar", "master")
	cached("k/malformed", "go", "foo!", "v1.0.0")
	cached("k/npm", "npm", "a!b", "1.0.0")
	blocked("github.com/!azure/x", "v1.0.0")
	blocked("github.com/Azure/x", "v1.0.0")
	blocked("github.com/!azure/z", "v1.0.0")
	blocked("github.com/Azure/z", "v1.0.0")

	for range 2 {
		exec(string(up))

		var got []struct{ Name, Version string }
		if err := database.NewRaw(`SELECT name, version FROM cached_artifacts WHERE tenant_id = ? ORDER BY storage_key`, tenant.ID).Scan(ctx, &got); err != nil {
			t.Fatal(err)
		}
		want := []struct{ Name, Version string }{
			{"github.com/Azure/x", "v1.0.0-RC1"},
			{"github.com/Azure/y", "v1.0.0"},
			{"foo!", "v1.0.0"},
			{"a!b", "1.0.0"},
			{"github.com/foo/bar", "master"},
		}
		if len(got) != len(want) {
			t.Fatalf("cached_artifacts = %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("cached_artifacts[%d] = %+v, want %+v", i, got[i], want[i])
			}
		}

		var names []string
		if err := database.NewRaw(`SELECT name FROM blocked_artifacts WHERE tenant_id = ? ORDER BY name`, tenant.ID).Scan(ctx, &names); err != nil {
			t.Fatal(err)
		}
		if len(names) != 2 || names[0] != "github.com/Azure/x" || names[1] != "github.com/Azure/z" {
			t.Errorf("blocked_artifacts names = %v, want one row per module under its own spelling", names)
		}
	}
}
