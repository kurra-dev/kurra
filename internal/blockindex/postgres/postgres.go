// Package postgres is the PostgreSQL implementation of blockindex.Store,
// against the blocked_artifacts table (internal/db/migrations).
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
)

type dbBlockedArtifact struct {
	bun.BaseModel `bun:"table:blocked_artifacts,alias:b"`

	ID             string          `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string          `bun:"tenant_id,notnull,type:uuid"`
	Ecosystem      string          `bun:"ecosystem,notnull"`
	Name           string          `bun:"name,notnull"`
	Version        string          `bun:"version,notnull"`
	Path           string          `bun:"path,notnull"`
	Gate           string          `bun:"gate,notnull"`
	Reasons        json.RawMessage `bun:"reasons,notnull,type:jsonb"`
	ReferenceIDs   json.RawMessage `bun:"reference_ids,notnull,type:jsonb"`
	FirstBlockedAt time.Time       `bun:"first_blocked_at,notnull"`
	LastBlockedAt  time.Time       `bun:"last_blocked_at,notnull"`
	BlockCount     int64           `bun:"block_count,notnull"`
	Status         string          `bun:"status,notnull"`
	ResolvedAt     *time.Time      `bun:"resolved_at"`
	AvailableAt    *time.Time      `bun:"available_at"`
	BlockedBy      *string         `bun:"blocked_by"`
	ResolvedBy     *string         `bun:"resolved_by"`
	Resolution     *string         `bun:"resolution"`
	BlockedByName  *string         `bun:"blocked_by_name,scanonly"`
	ResolvedByName *string         `bun:"resolved_by_name,scanonly"`
}

func (r dbBlockedArtifact) toDomain() blockindex.Entry {
	e := blockindex.Entry{
		ID: r.ID, TenantID: r.TenantID, Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version, Path: r.Path,
		Gate: r.Gate, FirstBlockedAt: r.FirstBlockedAt, LastBlockedAt: r.LastBlockedAt,
		BlockCount: r.BlockCount, Status: r.Status, ResolvedAt: r.ResolvedAt, AvailableAt: r.AvailableAt,
		BlockedBy: deref(r.BlockedBy), BlockedByName: deref(r.BlockedByName),
		ResolvedBy: deref(r.ResolvedBy), ResolvedByName: deref(r.ResolvedByName), Resolution: deref(r.Resolution),
	}
	_ = json.Unmarshal(r.Reasons, &e.Reasons)
	_ = json.Unmarshal(r.ReferenceIDs, &e.References)
	return e
}

// Store implements blockindex.Store.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

var _ blockindex.Store = (*Store)(nil)

func (s *Store) Upsert(ctx context.Context, e blockindex.Event, count int64, at time.Time) error {
	if !policy.ValidGate(e.Gate) {
		return fmt.Errorf("blockindex: upsert: unknown gate %q", e.Gate)
	}
	reasons, err := jsonList(e.Reasons)
	if err != nil {
		return err
	}
	refs, err := jsonList(e.References)
	if err != nil {
		return err
	}
	_, err = s.db.NewRaw(`
INSERT INTO blocked_artifacts AS b
    (tenant_id, ecosystem, name, version, path, gate, reasons, reference_ids,
     first_blocked_at, last_blocked_at, block_count, available_at, blocked_by)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (tenant_id, ecosystem, name, version, path, gate) DO UPDATE SET
    reasons         = EXCLUDED.reasons,
    reference_ids   = EXCLUDED.reference_ids,
    available_at    = EXCLUDED.available_at,
    blocked_by      = EXCLUDED.blocked_by,
    last_blocked_at = GREATEST(b.last_blocked_at, EXCLUDED.last_blocked_at),
    block_count     = b.block_count + EXCLUDED.block_count,
    status          = CASE WHEN ? THEN b.status ELSE 'active' END,
    resolved_at     = CASE WHEN ? THEN b.resolved_at ELSE NULL END,
    resolved_by     = CASE WHEN ? THEN b.resolved_by ELSE NULL END,
    resolution      = CASE WHEN ? THEN b.resolution ELSE NULL END`,
		e.TenantID, e.Ecosystem, e.Name, e.Version, e.Path, e.Gate, reasons, refs,
		at, at, max(count, 1), e.AvailableAt, nullable(e.BlockedBy),
		e.Backlog, e.Backlog, e.Backlog, e.Backlog).Exec(ctx)
	if err != nil {
		return fmt.Errorf("blockindex: upsert: %w", err)
	}
	return nil
}

func (s *Store) Resolve(ctx context.Context, tenantID, ecosystem, name, version string, gates []string, ch blockindex.Change) error {
	if len(gates) == 0 {
		return nil
	}
	q := s.db.NewUpdate().Model((*dbBlockedArtifact)(nil)).
		Set("status = ?", blockindex.StatusResolved).
		Set("resolved_at = now()").
		Set("resolved_by = ?", nullable(ch.By)).
		Set("resolution = ?", nullable(ch.Cause)).
		Where("tenant_id = ? AND ecosystem = ? AND name = ?", tenantID, ecosystem, name).
		Where("gate IN (?)", bun.List(gates)).
		Where("status IN (?)", bun.List([]string{blockindex.StatusActive, blockindex.StatusExcepted}))
	if version != "" {
		q = q.Where("version = ?", version)
	}
	if _, err := q.Exec(ctx); err != nil {
		return fmt.Errorf("blockindex: resolve: %w", err)
	}
	return nil
}

func (s *Store) MarkExcepted(ctx context.Context, tenantID, ecosystem, name, version string, gates []string, excepted bool, ch blockindex.Change) error {
	if len(gates) == 0 {
		return nil
	}
	from, to := blockindex.StatusActive, blockindex.StatusExcepted
	if !excepted {
		from, to = to, from
		ch = blockindex.Change{}
	}
	q := s.db.NewUpdate().Model((*dbBlockedArtifact)(nil)).
		Set("status = ?", to).
		Set("resolved_by = ?", nullable(ch.By)).
		Set("resolution = ?", nullable(ch.Cause)).
		Where("tenant_id = ? AND ecosystem = ? AND name = ?", tenantID, ecosystem, name).
		Where("gate IN (?)", bun.List(gates)).
		Where("status = ?", from)
	if version != "" {
		q = q.Where("version = ?", version)
	}
	if _, err := q.Exec(ctx); err != nil {
		return fmt.Errorf("blockindex: mark excepted: %w", err)
	}
	return nil
}

func (s *Store) ListOpen(ctx context.Context, gates []string, afterID string, limit int) ([]blockindex.Entry, error) {
	if len(gates) == 0 {
		return nil, nil
	}
	q := s.db.NewSelect().Model((*dbBlockedArtifact)(nil)).
		Where("b.status IN (?)", bun.List([]string{blockindex.StatusActive, blockindex.StatusExcepted})).
		Where("b.gate IN (?)", bun.List(gates))
	if afterID != "" {
		q = q.Where("b.id > ?", afterID)
	}
	var rows []dbBlockedArtifact
	if err := q.OrderExpr("b.id ASC").Limit(limit).Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("blockindex: list open: %w", err)
	}
	out := make([]blockindex.Entry, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SetStatus(ctx context.Context, tenantID, id, status string, ch blockindex.Change) (blockindex.Entry, error) {
	if _, err := uuid.Parse(id); err != nil {
		return blockindex.Entry{}, blockindex.ErrNotFound
	}
	if status == blockindex.StatusActive {
		ch = blockindex.Change{}
	}
	var row dbBlockedArtifact
	err := s.db.NewRaw(`
UPDATE blocked_artifacts AS b
SET status = ?, resolved_at = CASE WHEN ? = 'resolved' THEN now() ELSE NULL END,
    resolved_by = ?, resolution = ?
WHERE b.tenant_id = ? AND b.id = ?
RETURNING b.*, `+actorNames, status, status, nullable(ch.By), nullable(ch.Cause), tenantID, id).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return blockindex.Entry{}, blockindex.ErrNotFound
	}
	if err != nil {
		return blockindex.Entry{}, fmt.Errorf("blockindex: set status: %w", err)
	}
	return row.toDomain(), nil
}

func (s *Store) ActiveVersions(ctx context.Context, tenantID, ecosystem, name string) ([]blockindex.RefusedFile, error) {
	var rows []struct {
		Version      string          `bun:"version"`
		Path         string          `bun:"path"`
		Reasons      json.RawMessage `bun:"reasons"`
		ReferenceIDs json.RawMessage `bun:"reference_ids"`
	}
	err := s.db.NewSelect().Model((*dbBlockedArtifact)(nil)).
		ColumnExpr("DISTINCT b.version, b.path, b.reasons, b.reference_ids").
		Where("b.tenant_id = ? AND b.ecosystem = ? AND b.name = ?", tenantID, ecosystem, name).
		Where("b.status = ?", blockindex.StatusActive).
		Where("b.gate IN (?)", bun.List(blockindex.ListedGates)).
		Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("blockindex: active versions: %w", err)
	}
	// One file can be refused by several gates; it is returned once, with
	// what every gate said.
	var out []blockindex.RefusedFile
	index := map[[2]string]int{}
	for _, r := range rows {
		key := [2]string{r.Version, r.Path}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, blockindex.RefusedFile{Version: r.Version, Path: r.Path})
		}
		var reasons, refs []string
		_ = json.Unmarshal(r.Reasons, &reasons)
		_ = json.Unmarshal(r.ReferenceIDs, &refs)
		out[i].Reasons = append(out[i].Reasons, reasons...)
		out[i].References = append(out[i].References, refs...)
	}
	return out, nil
}

// ActiveVersionsByEcosystem implements blockindex.EcosystemLister.
func (s *Store) ActiveVersionsByEcosystem(ctx context.Context, tenantID, ecosystem string) ([]blockindex.RefusedVersion, error) {
	var rows []blockindex.RefusedVersion
	err := s.db.NewSelect().Model((*dbBlockedArtifact)(nil)).
		ColumnExpr("DISTINCT b.name, b.version").
		Where("b.tenant_id = ? AND b.ecosystem = ? AND b.version <> ''", tenantID, ecosystem).
		Where("b.status = ?", blockindex.StatusActive).
		Where("b.gate IN (?)", bun.List(blockindex.ListedGates)).
		Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("blockindex: active versions by ecosystem: %w", err)
	}
	return rows, nil
}

func (s *Store) ResolveAged(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.NewUpdate().Model((*dbBlockedArtifact)(nil)).
		Set("status = ?", blockindex.StatusResolved).
		Set("resolved_at = ?", now).
		Set("resolved_by = NULL").
		Set("resolution = ?", blockindex.CauseReleaseAge).
		Where("status = ? AND available_at IS NOT NULL AND available_at <= ?", blockindex.StatusActive, now).
		Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("blockindex: resolve aged: %w", err)
	}
	return res.RowsAffected()
}

func (s *Store) PruneResolved(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.NewDelete().Model((*dbBlockedArtifact)(nil)).
		Where("status = ? AND resolved_at < ?", blockindex.StatusResolved, cutoff).
		Exec(ctx)
	if err != nil {
		return 0, fmt.Errorf("blockindex: prune: %w", err)
	}
	return res.RowsAffected()
}

func (s *Store) List(ctx context.Context, tenantID string, f blockindex.Filter) (blockindex.Page, error) {
	return s.ListAcross(ctx, []string{tenantID}, f)
}

func (s *Store) ListAcross(ctx context.Context, tenantIDs []string, f blockindex.Filter) (blockindex.Page, error) {
	if len(tenantIDs) == 0 {
		return blockindex.Page{Entries: []blockindex.Entry{}}, nil
	}
	limit := pagination.BoundLimit(f.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	q := s.db.NewSelect().Model((*dbBlockedArtifact)(nil)).ColumnExpr("b.*").ColumnExpr(actorNames).
		Where("b.tenant_id IN (?)", bun.List(tenantIDs))
	if len(f.Statuses) > 0 {
		q = q.Where("b.status IN (?)", bun.List(f.Statuses))
	}
	if len(f.Gates) > 0 {
		q = q.Where("b.gate IN (?)", bun.List(f.Gates))
	}
	if len(f.Ecosystems) > 0 {
		q = q.Where("b.ecosystem IN (?)", bun.List(f.Ecosystems))
	}
	if f.Q != "" {
		q = q.Where("b.name ILIKE ?", "%"+escapeLike(f.Q)+"%")
	}
	if f.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(f.Cursor, 2)
		if err != nil {
			return blockindex.Page{}, fmt.Errorf("blockindex: %w", err)
		}
		at, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return blockindex.Page{}, fmt.Errorf("blockindex: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(b.last_blocked_at, b.id) < (?, ?)", at, id)
	}

	var rows []dbBlockedArtifact
	if err := q.OrderExpr("b.last_blocked_at DESC, b.id DESC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return blockindex.Page{}, fmt.Errorf("blockindex: list: %w", err)
	}
	var page blockindex.Page
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.LastBlockedAt.UTC().Format(time.RFC3339Nano), last.ID)
	}
	page.Entries = make([]blockindex.Entry, len(rows))
	for i, r := range rows {
		page.Entries[i] = r.toDomain()
	}
	return page, nil
}

func (s *Store) Get(ctx context.Context, tenantID, id string) (blockindex.Entry, error) {
	if _, err := uuid.Parse(id); err != nil {
		return blockindex.Entry{}, blockindex.ErrNotFound
	}
	var row dbBlockedArtifact
	err := s.db.NewSelect().Model(&row).ColumnExpr("b.*").ColumnExpr(actorNames).
		Where("b.tenant_id = ? AND b.id = ?", tenantID, id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return blockindex.Entry{}, blockindex.ErrNotFound
	}
	if err != nil {
		return blockindex.Entry{}, fmt.Errorf("blockindex: get: %w", err)
	}
	return row.toDomain(), nil
}

func jsonList(v []string) (json.RawMessage, error) {
	if v == nil {
		v = []string{}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("blockindex: encode: %w", err)
	}
	return raw, nil
}

const uuidPattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`

// actorName is the display name of the actor in column col of b: a user's
// email, or the name of a service principal of b's tenant; NULL otherwise.
func actorName(col string) string {
	id := fmt.Sprintf("substr(b.%s, %d)", col, len(auth.ServicePrincipalActorPrefix)+1)
	return fmt.Sprintf(`CASE
    WHEN b.%[1]s ~ '%[2]s' THEN (SELECT u.email FROM users AS u WHERE u.id = b.%[1]s::uuid)
    WHEN b.%[1]s LIKE '%[3]s%%' AND %[4]s ~ '%[2]s'
        THEN (SELECT sp.name FROM service_principals AS sp WHERE sp.id = %[4]s::uuid AND sp.tenant_id = b.tenant_id)
END`, col, uuidPattern, auth.ServicePrincipalActorPrefix, id)
}

// actorNames selects BlockedByName and ResolvedByName.
var actorNames = actorName("blocked_by") + " AS blocked_by_name, " + actorName("resolved_by") + " AS resolved_by_name"

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
