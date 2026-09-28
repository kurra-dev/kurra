package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
)

// auditHashInput is the canonical, deterministic shape hashed to
// produce each chained row's Hash — see Store.Record's doc for the
// write-path protocol this feeds. Field order here doesn't affect
// determinism (encoding/json always emits struct fields in declaration
// order and sorts map keys), but is kept stable regardless: changing it
// would silently break verification of every row already hashed under
// the old shape.
type auditHashInput struct {
	Seq            int64          `json:"seq"`
	ChainKey       string         `json:"chain_key"`
	Actor          string         `json:"actor"`
	Action         string         `json:"action"`
	Artifact       string         `json:"artifact"`
	Detail         string         `json:"detail"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	TenantID       string         `json:"tenant_id"`
	OrganizationID string         `json:"organization_id"`
	CreatedAt      string         `json:"created_at"`
	PrevHash       string         `json:"prev_hash"`
}

// chainKey returns the hash-chain e belongs to — tenant_id when set,
// else organization_id (a real organization, or "" for a true
// system-level event with neither set at all). Three disjoint chains,
// never one global chain: concurrent writers to different chains never
// contend with each other (see Record's own advisory-lock doc).
func chainKey(e audit.Event) (column, value string) {
	if e.TenantID != "" {
		return "tenant_id", e.TenantID
	}
	return "organization_id", e.OrganizationID
}

// computeAuditHash recomputes exactly what Record stored as Hash for a
// row at seq in chain (chainCol, chainVal), given its own content and
// the previous row's hash — the single function both the write path
// (Record) and the read path (VerifyChain, independently, potentially
// from an entirely different process — see cmd/auditverify) call, so
// they can never drift out of sync with each other.
//
// createdAt is truncated to microsecond precision before hashing —
// deliberately: Postgres's timestamptz only stores microsecond
// precision, so hashing a full-nanosecond Go time.Time here and a
// microsecond-truncated value on read-back (after a round trip through
// the database) would make every row fail verification on a rounding
// artifact, not a real tamper finding.
func computeAuditHash(seq int64, chainCol, chainVal string, e audit.Event, createdAt time.Time, prevHash string) (string, error) {
	input := auditHashInput{
		Seq:            seq,
		ChainKey:       chainCol + ":" + chainVal,
		Actor:          e.Actor,
		Action:         e.Action,
		Artifact:       e.Artifact,
		Detail:         e.Detail,
		Metadata:       e.Metadata,
		TenantID:       e.TenantID,
		OrganizationID: e.OrganizationID,
		CreatedAt:      createdAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano),
		PrevHash:       prevHash,
	}
	b, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// VerifyChainResult is one chain's VerifyChain outcome.
type VerifyChainResult struct {
	// ChainColumn/ChainValue name the chain checked — "tenant_id"/a
	// tenant id, or "organization_id"/an organization id (empty value
	// for the system chain: no tenant, no organization).
	ChainColumn, ChainValue string
	// RowsChecked is every row this chain has, chained or not.
	RowsChecked int
	// RowsUnchained counts the leading run of legacy rows recorded
	// before hash chaining existed (prev_hash and hash both "") — the
	// documented cutover point, never itself a tamper finding.
	RowsUnchained int
	// FirstBadSeq is the seq of the first row whose stored hash doesn't
	// match what's independently recomputed from its own content plus
	// the previous row's hash — 0 when the whole chain verifies clean.
	FirstBadSeq int64
	// FirstBadReason describes FirstBadSeq's mismatch — empty when
	// FirstBadSeq is 0.
	FirstBadReason string
}

// OK reports whether this chain verified clean — no row's stored hash
// disagreed with an independent recomputation.
func (r VerifyChainResult) OK() bool { return r.FirstBadSeq == 0 }

// VerifyChain walks one hash chain — tenantID when non-empty, else
// organizationID (pass both empty for the system chain) — in seq order
// and, for every row recorded after this feature's cutover, recomputes
// its hash independently via the same computeAuditHash the write path
// used, comparing against what's actually stored. Reports the first
// disagreement, if any: the real, checkable-by-a-separate-process
// change-detection PCI-DSS 10.5.5 asks for — see cmd/auditverify, the
// only intended caller of this in practice; nothing about this method
// depends on any state kurra's own server process holds at write time.
//
// A row with hash == "" (prev_hash == "" too, always paired — see
// Record) is treated as a legacy pre-chaining row, not a mismatch, but
// only as a *leading* run: once a chained row has been seen, a later
// row reverting to hash == "" is exactly the kind of inconsistency this
// exists to catch, and is reported like any other mismatch.
func (s *Store) VerifyChain(ctx context.Context, tenantID, organizationID string) (VerifyChainResult, error) {
	column, value := "tenant_id", tenantID
	if tenantID == "" {
		column, value = "organization_id", organizationID
	}
	result := VerifyChainResult{ChainColumn: column, ChainValue: value}

	q := s.db.NewSelect().Model((*dbAuditEvent)(nil)).Where(column+" = ?", value)
	if column == "organization_id" {
		q = q.Where("tenant_id = ?", "")
	}
	var rows []dbAuditEvent
	if err := q.OrderExpr("seq ASC").Scan(ctx, &rows); err != nil {
		return result, fmt.Errorf("audit: verify chain: %w", err)
	}

	prevHash := ""
	seenChained := false
	for _, r := range rows {
		result.RowsChecked++
		if !seenChained && r.Hash == "" && r.PrevHash == "" {
			result.RowsUnchained++
			continue
		}
		seenChained = true

		if r.PrevHash != prevHash {
			result.FirstBadSeq = r.Seq
			result.FirstBadReason = fmt.Sprintf("prev_hash = %q, chain expected %q", r.PrevHash, prevHash)
			return result, nil
		}
		e := audit.Event{
			Actor: r.Actor, Action: r.Action, Artifact: r.Artifact, Detail: r.Detail,
			Metadata: r.Metadata, TenantID: r.TenantID, OrganizationID: r.OrganizationID,
		}
		wantHash, err := computeAuditHash(r.Seq, column, value, e, r.CreatedAt, r.PrevHash)
		if err != nil {
			return result, fmt.Errorf("audit: verify chain: recompute hash for seq %d: %w", r.Seq, err)
		}
		if wantHash != r.Hash {
			result.FirstBadSeq = r.Seq
			result.FirstBadReason = fmt.Sprintf("hash = %q, recomputed %q", r.Hash, wantHash)
			return result, nil
		}
		prevHash = r.Hash
	}
	return result, nil
}
