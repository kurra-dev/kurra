package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// dbAuditEvent is the audit_events row model for writes. Kept private to
// this package rather than tagged directly on audit.Event — see
// the architecture doc. Insert-only: there is no toDomain/read path here
// since audit.Store has no read method in this pass (see audit.Store's
// doc).
type dbAuditEvent struct {
	bun.BaseModel `bun:"table:audit_events,alias:ae"`

	ID             string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string    `bun:"tenant_id,notnull"`
	OrganizationID string    `bun:"organization_id,notnull"`
	Actor          string    `bun:"actor,notnull"`
	Action         string    `bun:"action,notnull"`
	Artifact       string    `bun:"artifact,notnull"`
	Detail         string    `bun:"detail,notnull"`
	CreatedAt      time.Time `bun:"created_at,nullzero,notnull,default:current_timestamp"`
}
