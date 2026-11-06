package db_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"

	"github.com/kurra-dev/kurra/internal/db"
)

// Every migration applies, rolls back and applies again on an empty
// database, the way cmd/migrate's up and down run them.
func TestMigrationsRoundTrip(t *testing.T) {
	ctx := context.Background()
	database := scratchDatabase(t)

	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	for {
		applied := appliedMigrations(t, database)
		if applied == 0 {
			break
		}
		if err := db.Rollback(ctx, database); err != nil {
			t.Fatalf("migrate down: %v", err)
		}
		if appliedMigrations(t, database) == applied {
			t.Fatal("migrate down rolled nothing back")
		}
	}
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate up after rolling back: %v", err)
	}
}

// Each migration's down puts the schema back exactly as it found it, so a
// later down that relies on that state (a constraint's name, an index's
// predicate) still applies.
func TestMigrationDownsRestoreSchema(t *testing.T) {
	ctx := context.Background()
	database := scratchDatabase(t)
	migrator := migrate.NewMigrator(database, db.Migrations)
	// Some downs read bun_migrations.
	if err := migrator.Init(ctx); err != nil {
		t.Fatalf("init migrator: %v", err)
	}

	// A down must also apply to a table that holds rows.
	seed := map[string]string{
		"20260927190000": "INSERT INTO organizations (name) VALUES ('Acme')",
	}
	// Snapshot lines a down can't restore: Postgres can't drop an enum value.
	unrestorable := map[string]string{
		"20260905232415": "type membership_role ",
	}

	for _, m := range db.Migrations.Sorted() {
		snapshot := func() string {
			s := schemaSnapshot(t, database)
			if prefix, ok := unrestorable[m.Name]; ok {
				s = dropLines(s, prefix)
			}
			return s
		}
		before := snapshot()
		if err := m.Up(ctx, migrator, &m); err != nil {
			t.Fatalf("%s: up: %v", m, err)
		}
		if q, ok := seed[m.Name]; ok {
			if _, err := database.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: seed: %v", m, err)
			}
		}
		// A failed down rolls back with its transaction, leaving the
		// migration applied, so the next one can still be checked.
		if err := m.Down(ctx, migrator, &m); err != nil {
			t.Errorf("%s: down: %v", m, err)
			continue
		}
		if after := snapshot(); after != before {
			t.Errorf("%s: down left a different schema than up found:\n%s", m, schemaDiff(before, after))
		}
		if err := m.Up(ctx, migrator, &m); err != nil {
			t.Fatalf("%s: up after down: %v", m, err)
		}
		if _, ok := seed[m.Name]; ok {
			if _, err := database.ExecContext(ctx, "TRUNCATE organizations CASCADE"); err != nil {
				t.Fatalf("%s: clear seed: %v", m, err)
			}
		}
	}
}

// scratchDatabase creates an empty database next to KURRA_TEST_DATABASE_URL's
// and drops it when the test ends.
func scratchDatabase(t *testing.T) *bun.DB {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	name := "kurra_scratch_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	u.Path = "/" + name
	database, err := db.Connect(ctx, u.String())
	if err != nil {
		t.Fatalf("connect to %s: %v", name, err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func appliedMigrations(t *testing.T, database *bun.DB) int {
	t.Helper()
	status, err := db.Status(context.Background(), database)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	return len(status.Applied())
}

// schemaSnapshot lists the public schema's objects, one per line, leaving
// out column order, bun's own bookkeeping tables and extensions, which a
// down leaves installed because other databases' objects may share them.
func schemaSnapshot(t *testing.T, database *bun.DB) string {
	t.Helper()
	var lines []string
	err := database.NewRaw(`
SELECT line FROM (
  SELECT format('column %s.%s %s %s default=%s', c.relname, a.attname,
                format_type(a.atttypid, a.atttypmod),
                CASE WHEN a.attnotnull THEN 'not null' ELSE 'null' END,
                pg_get_expr(d.adbin, d.adrelid)) AS line
    FROM pg_attribute a
    JOIN pg_class c ON c.oid = a.attrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
    LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
   WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm')
     AND a.attnum > 0 AND NOT a.attisdropped
  UNION ALL
  SELECT format('constraint %s.%s %s', c.relname, k.conname, pg_get_constraintdef(k.oid))
    FROM pg_constraint k
    JOIN pg_class c ON c.oid = k.conrelid
    JOIN pg_namespace n ON n.oid = c.relnamespace
   WHERE n.nspname = 'public'
  UNION ALL
  SELECT format('index %s', indexdef) FROM pg_indexes WHERE schemaname = 'public'
  UNION ALL
  SELECT format('relation %s %s', c.relname, c.relkind)
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
   WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm', 'S')
  UNION ALL
  SELECT format('view %s %s', viewname, definition) FROM pg_views WHERE schemaname = 'public'
  UNION ALL
  SELECT format('type %s %s', t.typname,
                (SELECT string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder) FROM pg_enum e WHERE e.enumtypid = t.oid))
    FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
   WHERE n.nspname = 'public' AND t.typtype IN ('e', 'd', 'c')
     AND NOT EXISTS (SELECT 1 FROM pg_class c WHERE c.oid = t.typrelid AND c.relkind <> 'c')
  UNION ALL
  SELECT format('function %s', regexp_replace(pg_get_functiondef(p.oid), '\s+', ' ', 'g'))
    FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
   WHERE n.nspname = 'public' AND p.prokind IN ('f', 'p')
     AND NOT EXISTS (SELECT 1 FROM pg_depend e WHERE e.classid = 'pg_proc'::regclass AND e.objid = p.oid AND e.deptype = 'e')
  UNION ALL
  SELECT format('trigger %s', pg_get_triggerdef(g.oid))
    FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
   WHERE n.nspname = 'public' AND NOT g.tgisinternal
) s
WHERE line NOT LIKE '% bun\_migration%'
ORDER BY line`).Scan(context.Background(), &lines)
	if err != nil {
		t.Fatalf("schema snapshot: %v", err)
	}
	return strings.Join(lines, "\n")
}

func dropLines(s, prefix string) string {
	var kept []string
	for l := range strings.SplitSeq(s, "\n") {
		if !strings.HasPrefix(l, prefix) {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

func schemaDiff(before, after string) string {
	in := func(s string) map[string]bool {
		m := map[string]bool{}
		for l := range strings.SplitSeq(s, "\n") {
			m[l] = true
		}
		return m
	}
	b, a := in(before), in(after)
	var out strings.Builder
	for l := range b {
		if !a[l] {
			fmt.Fprintf(&out, "- %s\n", l)
		}
	}
	for l := range a {
		if !b[l] {
			fmt.Fprintf(&out, "+ %s\n", l)
		}
	}
	return out.String()
}
