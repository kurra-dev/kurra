package postgres_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
)

// The removal columns and the queue of objects to delete come with a
// migration that must work on a database that never had the tables and on one
// that already has them, and must be reversible. It runs on a scratch database
// next to the shared one.
func TestSoftDeleteMigrationOnAFreshDatabase(t *testing.T) {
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

	name := "kurra_oci_migration_" + strconv.FormatInt(time.Now().UnixNano(), 36)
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

	has := func(table, column string) bool {
		var n int
		if err := scratch.NewRaw(`SELECT count(*) FROM information_schema.columns WHERE table_name = ? AND column_name = ?`, table, column).Scan(ctx, &n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	wantColumns := [][2]string{
		{"oci_repo_manifests", "removed_at"}, {"oci_repo_manifests", "removed_by"}, {"oci_repo_manifests", "tombstoned"},
		{"oci_tags", "removed_at"}, {"oci_repo_blobs", "hidden_at"}, {"oci_blobs", "touched_at"}, {"oci_pending_deletes", "storage_key"},
	}
	for _, c := range wantColumns {
		if !has(c[0], c[1]) {
			t.Errorf("%s.%s is missing after the migration", c[0], c[1])
		}
	}

	// Running the up migration's statements again changes nothing: an
	// environment that already has some of the columns is migrated too.
	up, err := os.ReadFile("../../db/migrations/20261004010000_oci_soft_delete.tx.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(db *bun.DB, sql string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, sql); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}
	exec(scratch, string(up))

	down, err := os.ReadFile("../../db/migrations/20261004010000_oci_soft_delete.tx.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(scratch, string(down))
	for _, c := range wantColumns {
		if has(c[0], c[1]) {
			t.Errorf("%s.%s is still there after the down migration", c[0], c[1])
		}
	}
	exec(scratch, string(up))
	for _, c := range wantColumns {
		if !has(c[0], c[1]) {
			t.Errorf("%s.%s is missing after migrating up again", c[0], c[1])
		}
	}
}
