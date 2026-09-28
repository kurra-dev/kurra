package api

import (
	"context"
	"io"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/audit"
)

// recordingAuditStore is a minimal audit.Store that only ever needs to
// capture what Record was called with — shared by every admin/invites
// handler test asserting a specific mutation now writes an audit
// Event (Actor/Action/TenantID/Detail), the way tenants.go's/
// organizations.go's already-instrumented handlers were tested.
// ListForTenant/ListDistinctActions are unused by any Deps.Audit
// caller (that's the read side, Deps.AuditStore) and panic if reached.
type recordingAuditStore struct {
	events []audit.Event
}

func (r *recordingAuditStore) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

func (r *recordingAuditStore) ListForTenant(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used by Deps.Audit")
}

func (r *recordingAuditStore) ListDistinctActions(context.Context, string, audit.Filter) ([]string, error) {
	panic("not used by Deps.Audit")
}

func (r *recordingAuditStore) ListForOrganization(context.Context, string, audit.Filter) (audit.Page, error) {
	panic("not used by Deps.Audit")
}

func (r *recordingAuditStore) ListForOrgTenants(context.Context, string, []string, bool, audit.Filter) (audit.Page, error) {
	panic("not used by Deps.Audit")
}

func (r *recordingAuditStore) ListDistinctActionsForOrgTenants(context.Context, string, []string, bool, audit.Filter) ([]string, error) {
	panic("not used by Deps.Audit")
}

var _ audit.Store = (*recordingAuditStore)(nil)

// newRecordingAudit wires a real *audit.Logger (the concrete type
// Deps.Audit holds) around a recordingAuditStore, so a handler's
// `if deps.Audit != nil { deps.Audit.Record(...) }` call is exercised
// for real rather than faked at the Deps.Audit level (there's no
// interface there to fake — audit.Logger is concrete by design, see
// its own doc).
func newRecordingAudit() (*audit.Logger, *recordingAuditStore) {
	store := &recordingAuditStore{}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	return audit.NewLogger(discard, store), store
}
