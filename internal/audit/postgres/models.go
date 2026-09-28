package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// dbAuditEvent is the audit_events row model, for both the insert side
// (Store.Record) and the read side (Store.ListForTenant). Kept private
// to this package rather than tagged directly on audit.Event — see
// the architecture doc. The table itself stays insert-only by
// application contract (audit.Store still has no update/delete method);
// this model is just the shape both of that interface's methods share.
type dbAuditEvent struct {
	bun.BaseModel `bun:"table:audit_events,alias:ae"`

	ID             string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string         `bun:"tenant_id,notnull"`
	OrganizationID string         `bun:"organization_id,notnull"`
	Actor          string         `bun:"actor,notnull"`
	Action         string         `bun:"action,notnull"`
	Artifact       string         `bun:"artifact,notnull"`
	Detail         string         `bun:"detail,notnull"`
	Metadata       map[string]any `bun:"metadata,type:jsonb"`
	CreatedAt      time.Time      `bun:"created_at,nullzero,notnull,default:current_timestamp"`
	// Seq/PrevHash/Hash back the hash-chain tamper-evidence feature —
	// see Store.Record's own doc. Deliberately not surfaced on
	// audit.Event: every ordinary caller (ListForTenant/
	// ListForOrganization's callers, enterprise/) has no use for them,
	// only Store.Record (writes them) and Store.VerifyChain (reads them
	// back independently) do.
	Seq      int64  `bun:"seq"`
	PrevHash string `bun:"prev_hash,notnull"`
	Hash     string `bun:"hash,notnull"`
}
