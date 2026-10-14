package postgres_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
)

// The slug-hold migration must cope with data written while a removed
// tenant's slug was free to reuse: a live and a removed tenant, or several
// removed ones, sharing a slug. It runs on a scratch database next to the
// shared one, because it drops the unique index for a moment.
func TestSlugHoldMigrationOnSharedSlugs(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = admin.Close() }()

	name := "kurra_slug_migration_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("cannot create a scratch database: %v", err)
	}
	defer func() {
		if _, err := admin.ExecContext(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
	}()
	scratchURL := *parsed
	scratchURL.Path = "/" + name
	scratch, err := db.Connect(ctx, scratchURL.String())
	if err != nil {
		t.Fatalf("connect to the scratch database: %v", err)
	}
	defer func() { _ = scratch.Close() }()
	if err := db.Migrate(ctx, scratch); err != nil {
		t.Fatalf("migrate a fresh database: %v", err)
	}

	const migration = "../../db/migrations/20261014090000_tenant_slug_hold_and_purge.tx."
	up, err := os.ReadFile(migration + "up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile(migration + "down.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := scratch.ExecContext(ctx, sql); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}

	// Back to the schema before the migration, then write what it allowed.
	exec(string(down))
	organization, err := orgpg.New(scratch).CreateOrganization(ctx, "Shared slugs")
	if err != nil {
		t.Fatal(err)
	}
	insert := func(slug, deletedAt, createdAt string) string {
		t.Helper()
		deleted := "NULL"
		if deletedAt != "" {
			deleted = "'" + deletedAt + "'"
		}
		var id string
		if err := scratch.NewRaw(`INSERT INTO tenants (organization_id, name, slug, deleted_at, created_at)
VALUES (?, 'T', ?, `+deleted+`, '`+createdAt+`') RETURNING id`, organization.ID, slug).Scan(ctx, &id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	live := insert("shared", "", "2026-03-01")
	oldRemoved := insert("shared", "2026-04-01", "2026-01-01")
	newRemoved := insert("shared", "2026-05-01", "2026-02-01")
	olderOnly := insert("gone", "2026-04-01", "2026-01-01")
	newerOnly := insert("gone", "2026-05-01", "2026-02-01")
	alone := insert("alone", "", "2026-01-01")

	exec(string(up))

	slugOf := func(id string) string {
		t.Helper()
		var slug string
		if err := scratch.NewRaw(`SELECT slug FROM tenants WHERE id = ?`, id).Scan(ctx, &slug); err != nil {
			t.Fatal(err)
		}
		return slug
	}
	for _, c := range []struct{ name, id, slug string }{
		{"the live tenant keeps its slug", live, "shared"},
		{"a tenant alone with its slug is untouched", alone, "alone"},
		{"with no live tenant, the latest removed one keeps the slug", newerOnly, "gone"},
	} {
		if got := slugOf(c.id); got != c.slug {
			t.Errorf("%s: slug = %q, want %q", c.name, got, c.slug)
		}
	}
	for _, c := range []struct{ name, id, base string }{
		{"a removed tenant sharing a live slug", oldRemoved, "shared"},
		{"a later removed tenant sharing a live slug", newRemoved, "shared"},
		{"an earlier removed tenant", olderOnly, "gone"},
	} {
		got := slugOf(c.id)
		want := c.base + "-del-" + strings.ReplaceAll(c.id, "-", "")[:8]
		if got != want {
			t.Errorf("%s: slug = %q, want %q", c.name, got, want)
		}
	}

	// From here on a removed tenant holds its slug.
	if _, err := scratch.ExecContext(ctx, `INSERT INTO tenants (organization_id, name, slug) VALUES (?, 'Dup', 'gone')`, organization.ID); err == nil {
		t.Error("a second tenant took the slug of a removed tenant")
	}
	// Only a removed tenant can carry the purge mark.
	if _, err := scratch.ExecContext(ctx, `UPDATE tenants SET purge_started_at = now() WHERE id = ?`, alone); err == nil {
		t.Error("a live tenant was marked as being purged")
	}
	if _, err := scratch.ExecContext(ctx, `UPDATE tenants SET purge_started_at = now() WHERE id = ?`, newerOnly); err != nil {
		t.Errorf("marking a removed tenant: %v", err)
	}

	// Reversible, and repeatable once reversed.
	exec(string(down))
	exec(string(up))
}
