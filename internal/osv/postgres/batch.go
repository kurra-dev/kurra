package postgres

import (
	"context"
	"slices"
	"sort"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/osv"
)

const (
	// maxBatchRecords and maxBatchRawBytes bound one UpsertBatch transaction.
	// The driver formats statements client-side, so statement size, not row
	// count, is the real limit.
	maxBatchRecords  = 500
	maxBatchRawBytes = 4 << 20

	// affectedInsertChunk caps the rows of one multi-row affected insert.
	affectedInsertChunk = 500

	// idLookupChunk caps the ids of one primary-key lookup.
	idLookupChunk = 1000
)

// AliasesByID implements osv.Store.
func (s *Store) AliasesByID(ctx context.Context, ids []string) (map[string][]string, error) {
	out := make(map[string][]string)
	ids = dedupeNonEmpty(ids)
	for chunk := range slices.Chunk(ids, idLookupChunk) {
		var rows []struct {
			ID      string   `bun:"id"`
			Aliases []string `bun:"aliases,array"`
		}
		err := s.db.NewSelect().
			TableExpr("osv_vulnerabilities").
			Column("id", "aliases").
			Where("id = ANY(?)", pgdialect.Array(chunk)).
			Where("withdrawn_at IS NULL").
			Scan(ctx, &rows)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.ID] = nonNilStrings(r.Aliases)
		}
	}
	return out, nil
}

func dedupeNonEmpty(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// batchEntry is one vulnerability mapped to its rows.
type batchEntry struct {
	vuln     dbVulnerability
	affected []dbAffectedPackage
}

// UpsertBatch implements osv.Store.
func (s *Store) UpsertBatch(ctx context.Context, vs []osv.Vulnerability) error {
	// Postgres rejects a second touch of one row in a single ON CONFLICT
	// statement, so keep only the newest record per id.
	newest := make(map[string]osv.Vulnerability, len(vs))
	for _, v := range vs {
		if prev, ok := newest[v.ID]; ok && v.Modified.Before(prev.Modified) {
			continue
		}
		newest[v.ID] = v
	}
	entries := make([]batchEntry, 0, len(newest))
	for _, v := range newest {
		row, affected, err := buildRows(v)
		if err != nil {
			return err
		}
		entries = append(entries, batchEntry{vuln: *row, affected: affected})
	}
	// One global lock order keeps overlapping concurrent batches from
	// deadlocking.
	sort.Slice(entries, func(i, j int) bool { return entries[i].vuln.ID < entries[j].vuln.ID })

	for start := 0; start < len(entries); {
		end, size := start, 0
		for end < len(entries) && end-start < maxBatchRecords {
			n := len(entries[end].vuln.Raw)
			if end > start && size+n > maxBatchRawBytes {
				break
			}
			size += n
			end++
		}
		if err := s.writeBatch(ctx, entries[start:end]); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// writeBatch writes entries in one transaction on a single connection; it
// must not call any other pooled Store method, or a bounded pool could
// deadlock against itself.
func (s *Store) writeBatch(ctx context.Context, entries []batchEntry) error {
	vulns := make([]dbVulnerability, len(entries))
	ids := make([]string, len(entries))
	var affected []dbAffectedPackage
	for i, e := range entries {
		vulns[i] = e.vuln
		ids[i] = e.vuln.ID
		affected = append(affected, e.affected...)
	}

	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := upsertVulnerabilityRows(ctx, tx, vulns); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*dbAffectedPackage)(nil)).
			Where("vulnerability_id = ANY(?)", pgdialect.Array(ids)).Exec(ctx); err != nil {
			return err
		}
		for chunk := range slices.Chunk(affected, affectedInsertChunk) {
			rows := chunk
			if _, err := tx.NewInsert().Model(&rows).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}
