package planlimit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
)

func connect(t *testing.T) *bun.DB {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	database, err := db.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(40)
	t.Cleanup(func() { database.Close() })
	return database
}

// scratch creates a throwaway one-column table and returns its name.
func scratch(t *testing.T, database *bun.DB) string {
	t.Helper()
	table := fmt.Sprintf("planlimit_scratch_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := database.ExecContext(context.Background(), "CREATE TABLE "+table+" (scope text NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = database.ExecContext(context.Background(), "DROP TABLE "+table) })
	return table
}

func countScope(t *testing.T, database *bun.DB, table, scope string) int {
	t.Helper()
	var n int
	if err := database.NewRaw("SELECT count(*) FROM "+table+" WHERE scope = ?", scope).Scan(context.Background(), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func countIn(table, scope string) CountFunc {
	return func(ctx context.Context, q bun.IDB) (int, error) {
		var n int
		err := q.NewRaw("SELECT count(*) FROM "+table+" WHERE scope = ?", scope).Scan(ctx, &n)
		return n, err
	}
}

func parallelInsert(t *testing.T, database *bun.DB, table, scope string, limit, workers int) (ok, full int) {
	t.Helper()
	var wg sync.WaitGroup
	var okN, fullN atomic.Int32
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := Insert(context.Background(), database,
				Claim{Resource: Tenants, Scope: scope, Limit: limit},
				countIn(table, scope),
				func(ctx context.Context, tx bun.Tx) error {
					_, err := tx.NewRaw("INSERT INTO "+table+" (scope) VALUES (?)", scope).Exec(ctx)
					return err
				})
			var le *Error
			switch {
			case err == nil:
				okN.Add(1)
			case errors.As(err, &le):
				fullN.Add(1)
			default:
				t.Errorf("Insert: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	return int(okN.Load()), int(fullN.Load())
}

func TestInsert_AdmitsExactlyLimit(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ok, full := parallelInsert(t, database, table, "a", 3, 10)
	if ok != 3 || full != 7 {
		t.Fatalf("ok=%d full=%d, want 3 and 7", ok, full)
	}
	if n := countScope(t, database, table, "a"); n != 3 {
		t.Fatalf("rows=%d, want 3", n)
	}
}

func TestInsert_AddingMany(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ctx := context.Background()
	add := func(n int) error {
		return Insert(ctx, database, Claim{Resource: Tenants, Scope: "a", Limit: 5, Adding: n}, countIn(table, "a"),
			func(ctx context.Context, tx bun.Tx) error {
				for i := 0; i < n; i++ {
					if _, err := tx.NewRaw("INSERT INTO " + table + " (scope) VALUES ('a')").Exec(ctx); err != nil {
						return err
					}
				}
				return nil
			})
	}
	if err := add(3); err != nil {
		t.Fatal(err)
	}
	var le *Error
	if err := add(3); !errors.As(err, &le) || le.Used != 3 || le.Limit != 5 {
		t.Fatalf("add(3) at 3/5 = %v, want *Error{Used:3, Limit:5}", err)
	}
	if err := add(2); err != nil {
		t.Fatalf("add(2) at 3/5: %v", err)
	}
	if n := countScope(t, database, table, "a"); n != 5 {
		t.Fatalf("rows=%d, want 5", n)
	}
}

func TestInsert_ZeroAddingMeansOne(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ok, _ := parallelInsert(t, database, table, "a", 1, 5)
	if ok != 1 {
		t.Fatalf("ok=%d, want 1", ok)
	}
}

func TestInsert_UnlimitedStillWorks(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ok, full := parallelInsert(t, database, table, "a", 0, 6)
	if ok != 6 || full != 0 {
		t.Fatalf("ok=%d full=%d, want 6 and 0", ok, full)
	}
}

func TestInsert_OtherScopeNotBlocked(t *testing.T) {
	database := connect(t)
	table := scratch(t, database)
	ctx := context.Background()

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := Lock(ctx, tx, Tenants, "scope-held"); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- Insert(ctx, database, Claim{Resource: Tenants, Scope: "scope-free", Limit: 1}, countIn(table, "scope-free"),
			func(ctx context.Context, tx bun.Tx) error { return nil })
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a different scope was blocked by a held lock")
	}
}

func TestInsert_UsesReadCommitted(t *testing.T) {
	database := connect(t)
	var level string
	err := Insert(context.Background(), database, Claim{Resource: Tenants, Scope: "iso"}, nil,
		func(ctx context.Context, tx bun.Tx) error {
			return tx.NewRaw("SHOW transaction_isolation").Scan(ctx, &level)
		})
	if err != nil {
		t.Fatal(err)
	}
	if level != "read committed" {
		t.Fatalf("isolation = %q", level)
	}
}

func TestLock_EmptyScopeRejected(t *testing.T) {
	database := connect(t)
	ctx := context.Background()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := Lock(ctx, tx, Tenants, ""); err == nil {
		t.Fatal("empty scope must be rejected")
	}
}

func TestLock_TimesOut(t *testing.T) {
	database := connect(t)
	ctx := context.Background()
	old := lockTimeout
	lockTimeout = "200ms"
	t.Cleanup(func() { lockTimeout = old })

	a, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Rollback()
	if err := Lock(ctx, a, Upstreams, "busy"); err != nil {
		t.Fatal(err)
	}
	b, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Rollback()
	if err := Lock(ctx, b, Upstreams, "busy"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Lock = %v, want ErrBusy", err)
	}
}

func TestLock_ScopeIsCaseInsensitive(t *testing.T) {
	database := connect(t)
	ctx := context.Background()
	a, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Rollback()
	if err := Lock(ctx, a, Tenants, "ABCDEF00-0000-0000-0000-000000000001"); err != nil {
		t.Fatal(err)
	}
	b, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Rollback()
	var got bool
	if err := b.NewRaw("SELECT pg_try_advisory_xact_lock(hashtextextended(?, 0))", "kurra.tenants:abcdef00-0000-0000-0000-000000000001").Scan(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("upper-case scope took a different lock than its lower-case form")
	}
}

// The seat lock predates this package; old and new replicas must contend on
// the same key during a rolling deploy.
func TestMembersKeyMatchesLegacy(t *testing.T) {
	database := connect(t)
	ctx := context.Background()
	org := "0b6b1c5e-1111-4222-8333-444455556666"

	a, err := database.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Rollback()
	if err := Lock(ctx, a, Members, org); err != nil {
		t.Fatal(err)
	}
	b, err := database.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Rollback()
	var got bool
	if err := b.NewRaw("SELECT pg_try_advisory_xact_lock(hashtextextended(?, 0))", "kurra.members:"+org).Scan(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("Members lock does not use the legacy kurra.members:<org> key")
	}
	if Key(Members, org) != "kurra.members:"+org {
		t.Fatalf("Key = %q", Key(Members, org))
	}
}

func TestNew_Panics(t *testing.T) {
	for _, name := range []string{"", "a:b", "a.b", "tenants"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%q) did not panic", name)
				}
			}()
			New(name)
		}()
	}
	if got := New("planlimit_test_unique").String(); !strings.Contains(got, "unique") {
		t.Fatalf("String = %q", got)
	}
}
