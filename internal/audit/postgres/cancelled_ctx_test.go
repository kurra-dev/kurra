package postgres_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	auditpg "github.com/kurra-dev/kurra/internal/audit/postgres"
)

// A client that disconnects after a mutation committed must not erase the
// audit event for it: the event is durably stored when Record is called with
// an already-cancelled context.
func TestRecordWithCancelledContextIsDurable(t *testing.T) {
	database := connectAndMigrate(t)
	bg := context.Background()
	store := auditpg.New(database)
	logger := audit.NewLogger(slog.Default(), store)

	tenantID := uniqueID("tenant")
	ctx, cancel := context.WithCancel(bg)
	cancel()

	for name, rec := range map[string]func(context.Context, audit.Event) error{
		"store":  store.Record,
		"logger": logger.Record,
	} {
		e := audit.Event{TenantID: tenantID, Actor: "u1", Action: "token.create", Detail: name}
		err := rec(ctx, e)
		t.Logf("%s.Record(cancelled ctx) err = %v", name, err)
		var n int
		if qerr := database.NewSelect().Table("audit_events").
			Where("tenant_id = ?", tenantID).Where("detail = ?", name).
			ColumnExpr("count(*)").Scan(bg, &n); qerr != nil {
			t.Fatal(qerr)
		}
		if n != 1 {
			t.Errorf("%s: audit event stored %d times after Record with a cancelled context, want 1", name, n)
		}
	}
}

// A write made on a cancelled context links into the chain like any other:
// the surrounding rows still verify and the next row points at it.
func TestStore_Record_CancelledContextKeepsChainValid(t *testing.T) {
	database := connectAndMigrate(t)
	store := auditpg.New(database)
	bg := context.Background()
	tenantID := uniqueID("tenant")

	cancelled, cancel := context.WithCancel(bg)
	cancel()

	for i, ctx := range []context.Context{bg, cancelled, bg} {
		e := audit.Event{TenantID: tenantID, Actor: "u1", Action: "chain.cancel", Detail: uniqueID("row")}
		if err := store.Record(ctx, e); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}

	result, err := store.VerifyChain(bg, tenantID, "")
	if err != nil {
		t.Fatalf("VerifyChain: %v", err)
	}
	if !result.OK() || result.RowsChecked != 3 || result.RowsUnchained != 0 {
		t.Fatalf("chain after a cancelled-context write = %+v, want 3 clean chained rows", result)
	}
}
