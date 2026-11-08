// Package postgres is the PostgreSQL implementation of osv.Store, built
// on bun (github.com/uptrace/bun) — same posture as
// internal/advisory/postgres, against osv_vulnerabilities/
// osv_affected_packages/osv_ecosystem_sync_state (internal/db/
// migrations).
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/osv"
)

// dbVulnerability is the osv_vulnerabilities row model.
type dbVulnerability struct {
	bun.BaseModel `bun:"table:osv_vulnerabilities,alias:v"`

	ID               string          `bun:"id,pk"`
	SchemaVersion    string          `bun:"schema_version,notnull"`
	Summary          string          `bun:"summary,notnull"`
	Details          string          `bun:"details,notnull"`
	Aliases          []string        `bun:"aliases,array,notnull"`
	Related          []string        `bun:"related,array,notnull"`
	Upstream         []string        `bun:"upstream,array,notnull"`
	PublishedAt      *time.Time      `bun:"published_at"`
	ModifiedAt       time.Time       `bun:"modified_at,notnull"`
	WithdrawnAt      *time.Time      `bun:"withdrawn_at"`
	Severity         json.RawMessage `bun:"severity,notnull"`
	References       json.RawMessage `bun:"references,notnull"`
	Credits          json.RawMessage `bun:"credits,notnull"`
	DatabaseSpecific json.RawMessage `bun:"database_specific,notnull"`
	Raw              json.RawMessage `bun:"raw,notnull"`
	IngestedAt       time.Time       `bun:"ingested_at,notnull,default:now()"`
}

// dbAffectedPackage is one osv_affected_packages row — one per
// osv.Affected entry of a Vulnerability. KurraEcosystem is nil when
// osv.NormalizeEcosystem finds no kurra adapter for this row's
// OSVEcosystem.
type dbAffectedPackage struct {
	bun.BaseModel `bun:"table:osv_affected_packages,alias:ap"`

	ID                int64           `bun:"id,pk,autoincrement"`
	VulnerabilityID   string          `bun:"vulnerability_id,notnull"`
	OSVEcosystem      string          `bun:"osv_ecosystem,notnull"`
	KurraEcosystem    *string         `bun:"kurra_ecosystem"`
	PackageName       string          `bun:"package_name,notnull"`
	LookupName        string          `bun:"lookup_name,notnull"`
	Purl              string          `bun:"purl"`
	Ranges            json.RawMessage `bun:"ranges,notnull"`
	Versions          []string        `bun:"versions,array,notnull"`
	EcosystemSpecific json.RawMessage `bun:"ecosystem_specific,notnull"`
	DatabaseSpecific  json.RawMessage `bun:"database_specific,notnull"`
}

// dbSyncState is the osv_ecosystem_sync_state row model.
type dbSyncState struct {
	bun.BaseModel `bun:"table:osv_ecosystem_sync_state,alias:s"`

	OSVEcosystem       string     `bun:"osv_ecosystem,pk"`
	KurraEcosystem     string     `bun:"kurra_ecosystem,notnull"`
	Enabled            bool       `bun:"enabled,notnull"`
	LastFullSyncAt     *time.Time `bun:"last_full_sync_at"`
	LastDeltaSyncAt    *time.Time `bun:"last_delta_sync_at"`
	LastModifiedCursor time.Time  `bun:"last_modified_cursor,notnull"`
	UpdatedAt          time.Time  `bun:"updated_at,notnull,default:now()"`

	LastCheckedAt        *time.Time `bun:"last_checked_at"`
	BootstrapAttemptedAt *time.Time `bun:"bootstrap_attempted_at"`
	BootstrapFailures    int        `bun:"bootstrap_failures,notnull,default:0"`
}

func (r *dbSyncState) toDomain() osv.SyncState {
	state := osv.SyncState{
		Enabled:        r.Enabled,
		KurraEcosystem: r.KurraEcosystem,
		ModifiedCursor: r.LastModifiedCursor,
	}
	if r.LastFullSyncAt != nil {
		state.LastFullSyncAt = *r.LastFullSyncAt
	}
	if r.LastDeltaSyncAt != nil {
		state.LastDeltaSyncAt = *r.LastDeltaSyncAt
	}
	if r.LastCheckedAt != nil {
		state.LastCheckedAt = *r.LastCheckedAt
	}
	if r.BootstrapAttemptedAt != nil {
		state.BootstrapAttemptedAt = *r.BootstrapAttemptedAt
	}
	state.BootstrapFailures = r.BootstrapFailures
	return state
}

// Store implements osv.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// nonNilStrings guards against bun writing a NULL into a NOT NULL text[]
// column when the source slice is nil (the common case: an OSV record
// with no aliases/related/versions at all) — the schema's own DEFAULT
// '{}' only applies to a column omitted from the INSERT entirely, not one
// explicitly set to NULL, and bun always sets every mapped column.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// marshalOrEmpty JSON-marshals v, falling back to empty (an empty-object
// or empty-array RawMessage, per fallback) if v is nil/zero — same NOT
// NULL reasoning as nonNilStrings, for the jsonb columns.
func marshalOrEmpty(v any, fallback json.RawMessage) (json.RawMessage, error) {
	if v == nil {
		return fallback, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func rawOrEmpty(raw json.RawMessage, fallback json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return fallback
	}
	return raw
}

// Upsert implements osv.Store — writes v's own row and replaces its full
// set of affected-package rows in one transaction, per Upsert's doc
// (OSV records are corrected in place, not versioned/accumulated).
func (s *Store) Upsert(ctx context.Context, v osv.Vulnerability) error {
	row, affectedRows, err := buildRows(v)
	if err != nil {
		return err
	}

	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := upsertVulnerabilityRows(ctx, tx, []dbVulnerability{*row}); err != nil {
			return err
		}

		if _, err := tx.NewDelete().Model((*dbAffectedPackage)(nil)).
			Where("vulnerability_id = ?", v.ID).Exec(ctx); err != nil {
			return err
		}

		if len(affectedRows) == 0 {
			return nil
		}
		_, err = tx.NewInsert().Model(&affectedRows).Exec(ctx)
		return err
	})
}

// buildRows maps v to its osv_vulnerabilities row and one
// osv_affected_packages row per Affected entry.
func buildRows(v osv.Vulnerability) (*dbVulnerability, []dbAffectedPackage, error) {
	severity, err := marshalOrEmpty(v.Severity, json.RawMessage(`[]`))
	if err != nil {
		return nil, nil, err
	}
	references, err := marshalOrEmpty(v.References, json.RawMessage(`[]`))
	if err != nil {
		return nil, nil, err
	}
	credits, err := marshalOrEmpty(v.Credits, json.RawMessage(`[]`))
	if err != nil {
		return nil, nil, err
	}

	row := &dbVulnerability{
		ID:               v.ID,
		SchemaVersion:    v.SchemaVersion,
		Summary:          v.Summary,
		Details:          v.Details,
		Aliases:          nonNilStrings(v.Aliases),
		Related:          nonNilStrings(v.Related),
		Upstream:         nonNilStrings(v.Upstream),
		ModifiedAt:       v.Modified,
		Severity:         severity,
		References:       references,
		Credits:          credits,
		DatabaseSpecific: rawOrEmpty(v.DatabaseSpecific, json.RawMessage(`{}`)),
		Raw:              v.Raw,
	}
	if !v.Published.IsZero() {
		row.PublishedAt = &v.Published
	}
	if !v.Withdrawn.IsZero() {
		row.WithdrawnAt = &v.Withdrawn
	}

	affectedRows := make([]dbAffectedPackage, len(v.Affected))
	for i, a := range v.Affected {
		_, _, kurraEco := osv.NormalizeEcosystem(a.Package.Ecosystem)
		ranges, err := marshalOrEmpty(a.Ranges, json.RawMessage(`[]`))
		if err != nil {
			return nil, nil, err
		}
		var kurraPtr *string
		if kurraEco != "" {
			kurraPtr = &kurraEco
		}
		affectedRows[i] = dbAffectedPackage{
			VulnerabilityID:   v.ID,
			OSVEcosystem:      a.Package.Ecosystem,
			KurraEcosystem:    kurraPtr,
			PackageName:       a.Package.Name,
			LookupName:        osv.LookupName(kurraEco, a.Package.Name),
			Purl:              a.Package.Purl,
			Ranges:            ranges,
			Versions:          nonNilStrings(a.Versions),
			EcosystemSpecific: rawOrEmpty(a.EcosystemSpecific, json.RawMessage(`{}`)),
			DatabaseSpecific:  rawOrEmpty(a.DatabaseSpecific, json.RawMessage(`{}`)),
		}
	}

	return row, affectedRows, nil
}

// upsertVulnerabilityRows writes rows with replace-on-conflict semantics.
func upsertVulnerabilityRows(ctx context.Context, tx bun.Tx, rows []dbVulnerability) error {
	_, err := tx.NewInsert().Model(&rows).
		On("CONFLICT (id) DO UPDATE").
		Set("schema_version = EXCLUDED.schema_version").
		Set("summary = EXCLUDED.summary").
		Set("details = EXCLUDED.details").
		Set("aliases = EXCLUDED.aliases").
		Set("related = EXCLUDED.related").
		Set("upstream = EXCLUDED.upstream").
		Set("published_at = EXCLUDED.published_at").
		Set("modified_at = EXCLUDED.modified_at").
		Set("withdrawn_at = EXCLUDED.withdrawn_at").
		Set("severity = EXCLUDED.severity").
		Set(`"references" = EXCLUDED."references"`).
		Set("credits = EXCLUDED.credits").
		Set("database_specific = EXCLUDED.database_specific").
		Set("raw = EXCLUDED.raw").
		Set("ingested_at = now()").
		Exec(ctx)
	return err
}

// affectedLookupRow is FindAffecting's raw scan shape — one
// osv_affected_packages row joined back to its parent
// osv_vulnerabilities row for the fields a caller actually needs.
type affectedLookupRow struct {
	VulnerabilityID   string          `bun:"vulnerability_id"`
	Summary           string          `bun:"summary"`
	Severity          json.RawMessage `bun:"severity"`
	Aliases           []string        `bun:"aliases,array"`
	Upstream          []string        `bun:"upstream,array"`
	PublishedAt       *time.Time      `bun:"published_at"`
	ModifiedAt        time.Time       `bun:"modified_at"`
	OSVEcosystem      string          `bun:"osv_ecosystem"`
	PackageName       string          `bun:"package_name"`
	Purl              string          `bun:"purl"`
	Ranges            json.RawMessage `bun:"ranges"`
	Versions          []string        `bun:"versions,array"`
	EcosystemSpecific json.RawMessage `bun:"ecosystem_specific"`
	DatabaseSpecific  json.RawMessage `bun:"database_specific"`
	RecordSpecific    json.RawMessage `bun:"record_specific"`
}

// FindAffecting implements osv.Store — see its doc. Only ever returns
// rows from a non-withdrawn vulnerability (v.withdrawn_at IS NULL), the
// hot-path index's own WHERE kurra_ecosystem IS NOT NULL condition is
// satisfied by kurraEcosystem always being non-empty here.
func (s *Store) FindAffecting(ctx context.Context, kurraEcosystem, packageName string) ([]osv.AffectedRecord, error) {
	var rows []affectedLookupRow
	err := s.db.NewSelect().
		TableExpr("osv_affected_packages AS ap").
		ColumnExpr(`ap.vulnerability_id, v.summary, v.severity, v.aliases, v.upstream, v.published_at, v.modified_at,
			ap.osv_ecosystem, ap.package_name, ap.purl, ap.ranges,
			ap.versions, ap.ecosystem_specific, ap.database_specific, v.database_specific AS record_specific`).
		Join("JOIN osv_vulnerabilities AS v ON v.id = ap.vulnerability_id").
		Where("ap.kurra_ecosystem = ?", kurraEcosystem).
		Where("ap.lookup_name = ?", osv.LookupName(kurraEcosystem, packageName)).
		Where("v.withdrawn_at IS NULL").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	return affectedRecords(rows)
}

var _ osv.FamilyFinder = (*Store)(nil)

// FindAffectingInFamily implements osv.FamilyFinder. Its predicate matches
// osv_affected_packages_family_idx.
func (s *Store) FindAffectingInFamily(ctx context.Context, family, lookupName string) ([]osv.AffectedRecord, error) {
	var rows []affectedLookupRow
	err := s.db.NewSelect().
		TableExpr("osv_affected_packages AS ap").
		ColumnExpr(`ap.vulnerability_id, v.summary, v.severity, v.aliases, v.upstream, v.published_at, v.modified_at,
			ap.osv_ecosystem, ap.package_name, ap.purl, ap.ranges,
			ap.versions, ap.ecosystem_specific, ap.database_specific, v.database_specific AS record_specific`).
		Join("JOIN osv_vulnerabilities AS v ON v.id = ap.vulnerability_id").
		Where("ap.kurra_ecosystem IS NULL").
		Where("split_part(ap.osv_ecosystem, ':', 1) = ?", family).
		Where("ap.lookup_name = ?", lookupName).
		Where("v.withdrawn_at IS NULL").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	return affectedRecords(rows)
}

func affectedRecords(rows []affectedLookupRow) ([]osv.AffectedRecord, error) {
	out := make([]osv.AffectedRecord, len(rows))
	for i, r := range rows {
		var severity []osv.Severity
		if err := json.Unmarshal(r.Severity, &severity); err != nil {
			return nil, err
		}
		var ranges []osv.Range
		if err := json.Unmarshal(r.Ranges, &ranges); err != nil {
			return nil, err
		}

		rec := osv.AffectedRecord{
			VulnerabilityID:  r.VulnerabilityID,
			Summary:          osv.SummaryOrDefault(r.Summary),
			Severity:         severity,
			Aliases:          r.Aliases,
			Upstream:         r.Upstream,
			DatabaseSpecific: r.RecordSpecific,
			Modified:         r.ModifiedAt,
		}
		if r.PublishedAt != nil {
			rec.Published = *r.PublishedAt
		}
		rec.Affected.Package.Ecosystem = r.OSVEcosystem
		rec.Affected.Package.Name = r.PackageName
		rec.Affected.Package.Purl = r.Purl
		rec.Affected.Ranges = ranges
		rec.Affected.Versions = r.Versions
		rec.Affected.EcosystemSpecific = r.EcosystemSpecific
		rec.Affected.DatabaseSpecific = r.DatabaseSpecific
		out[i] = rec
	}
	return out, nil
}

// GetSyncState implements osv.Store.
func (s *Store) GetSyncState(ctx context.Context, osvEcosystem string) (osv.SyncState, bool, error) {
	row := new(dbSyncState)
	err := s.db.NewSelect().Model(row).Where("osv_ecosystem = ?", osvEcosystem).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return osv.SyncState{}, false, nil
	}
	if err != nil {
		return osv.SyncState{}, false, err
	}
	return row.toDomain(), true, nil
}

// SetSyncState implements osv.Store — a full overwrite, see its doc.
func (s *Store) SetSyncState(ctx context.Context, osvEcosystem string, state osv.SyncState) error {
	row := &dbSyncState{
		OSVEcosystem:       osvEcosystem,
		KurraEcosystem:     state.KurraEcosystem,
		Enabled:            state.Enabled,
		LastModifiedCursor: state.ModifiedCursor,
		BootstrapFailures:  state.BootstrapFailures,
	}
	if !state.LastCheckedAt.IsZero() {
		row.LastCheckedAt = &state.LastCheckedAt
	}
	if !state.BootstrapAttemptedAt.IsZero() {
		row.BootstrapAttemptedAt = &state.BootstrapAttemptedAt
	}
	if !state.LastFullSyncAt.IsZero() {
		row.LastFullSyncAt = &state.LastFullSyncAt
	}
	if !state.LastDeltaSyncAt.IsZero() {
		row.LastDeltaSyncAt = &state.LastDeltaSyncAt
	}

	_, err := s.db.NewInsert().Model(row).
		On("CONFLICT (osv_ecosystem) DO UPDATE").
		Set("kurra_ecosystem = EXCLUDED.kurra_ecosystem").
		Set("enabled = EXCLUDED.enabled").
		Set("last_full_sync_at = EXCLUDED.last_full_sync_at").
		Set("last_delta_sync_at = EXCLUDED.last_delta_sync_at").
		Set("last_modified_cursor = EXCLUDED.last_modified_cursor").
		Set("last_checked_at = EXCLUDED.last_checked_at").
		Set("bootstrap_attempted_at = EXCLUDED.bootstrap_attempted_at").
		Set("bootstrap_failures = EXCLUDED.bootstrap_failures").
		Set("updated_at = now()").
		Exec(ctx)
	return err
}

// ListEnabledEcosystems implements osv.Store.
func (s *Store) ListEnabledEcosystems(ctx context.Context) ([]string, error) {
	var ecosystems []string
	err := s.db.NewSelect().Model((*dbSyncState)(nil)).
		Column("osv_ecosystem").
		Where("enabled = TRUE").
		Scan(ctx, &ecosystems)
	return ecosystems, err
}

var _ osv.Store = (*Store)(nil)
