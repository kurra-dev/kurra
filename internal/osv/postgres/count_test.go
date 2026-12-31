package postgres_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	osvpg "github.com/kurra-dev/kurra/internal/osv/postgres"
)

func TestStore_CountLiveFollowsWrites(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := osvpg.New(database).CountLive(ctx); err != nil {
		t.Fatalf("CountLive: %v", err)
	}

	tx, err := database.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Other writers wait until the rollback, so the count moves only with
	// the writes below and nothing they make is kept.
	exec(t, tx, `LOCK TABLE osv_vulnerabilities IN SHARE ROW EXCLUSIVE MODE`)

	count := func() int {
		t.Helper()
		var n int
		if err := tx.NewRaw(`SELECT coalesce(sum(live), 0) FROM osv_live_counts`).Scan(ctx, &n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	var exact int
	if err := tx.NewRaw(`SELECT count(*) FROM osv_vulnerabilities WHERE withdrawn_at IS NULL`).Scan(ctx, &exact); err != nil {
		t.Fatalf("exact count: %v", err)
	}
	before := count()
	if before != exact {
		t.Fatalf("running count = %d, the table holds %d live records", before, exact)
	}

	id := "GHSA-test-" + t.Name() + "-" + runSuffix
	insert := `INSERT INTO osv_vulnerabilities (id, schema_version, modified_at, withdrawn_at, raw)
		VALUES (?, '1.6.0', now(), ?, '{}')
		ON CONFLICT (id) DO UPDATE SET withdrawn_at = EXCLUDED.withdrawn_at`
	steps := []struct {
		name string
		sql  string
		args []any
		want int
	}{
		{"insert one live and one withdrawn", `INSERT INTO osv_vulnerabilities (id, schema_version, modified_at, withdrawn_at, raw)
			VALUES (?, '1.6.0', now(), NULL, '{}'), (?, '1.6.0', now(), now(), '{}')`, []any{id + "-a", id + "-b"}, before + 1},
		{"withdraw the live one", `UPDATE osv_vulnerabilities SET withdrawn_at = now() WHERE id = ?`, []any{id + "-a"}, before},
		{"an upsert brings one back", insert, []any{id + "-b", nil}, before + 1},
		{"an upsert of an unchanged live record", insert, []any{id + "-b", nil}, before + 1},
		{"an upsert that inserts a live record", insert, []any{id + "-c", nil}, before + 2},
		{"delete a live and a withdrawn record", `DELETE FROM osv_vulnerabilities WHERE id IN (?, ?)`, []any{id + "-a", id + "-b"}, before + 1},
	}
	for _, s := range steps {
		exec(t, tx, s.sql, s.args...)
		if got := count(); got != s.want {
			t.Fatalf("%s: count = %d, want %d", s.name, got, s.want)
		}
	}
}

func exec(t *testing.T, tx bun.Tx, query string, args ...any) {
	t.Helper()
	if _, err := tx.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}
