// Package postgres is the PostgreSQL implementation of
// artifactgovernance.Store.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

type dbOverride struct {
	bun.BaseModel `bun:"table:artifact_governance_overrides,alias:g"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Ecosystem string    `bun:"ecosystem,notnull"`
	Name      string    `bun:"name,notnull"`
	Version   *string   `bun:"version"`
	Decision  string    `bun:"decision,notnull"`
	Reason    string    `bun:"reason,notnull"`
	SetBy     *string   `bun:"set_by"`
	SetAt     time.Time `bun:"set_at,notnull,default:now()"`

	Scope               string          `bun:"scope,notnull,default:'all'"`
	AcceptedAdvisoryIDs json.RawMessage `bun:"accepted_advisory_ids,notnull,type:jsonb"`
	ExpiresAt           *time.Time      `bun:"expires_at"`

	// SetByName is users.email, joined by ListOverridesPage only.
	SetByName *string `bun:"set_by_name,scanonly"`
}

func (r dbOverride) toDomain() artifactgovernance.Override {
	o := artifactgovernance.Override{
		Ecosystem: r.Ecosystem,
		Name:      r.Name,
		Version:   strVal(r.Version),
		Decision:  decisionFromString(r.Decision),
		Reason:    r.Reason,
		SetBy:     strVal(r.SetBy),
		SetByName: strVal(r.SetByName),
		SetAt:     r.SetAt,
		Scope:     r.Scope,
		ExpiresAt: r.ExpiresAt,
	}
	_ = json.Unmarshal(r.AcceptedAdvisoryIDs, &o.AcceptedAdvisoryIDs)
	return o
}

func acceptedIDs(ids []string) json.RawMessage {
	if len(ids) == 0 {
		return json.RawMessage(`[]`)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return raw
}

func scopeOrAll(scope string) string {
	if scope == "" {
		return artifactgovernance.ScopeAll
	}
	return scope
}

func decisionFromString(s string) policy.Decision {
	switch s {
	case "allow":
		return policy.Allow
	default:
		return policy.Block // the CHECK constraint allows only block and allow
	}
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Store implements artifactgovernance.Store against a *bun.DB opened
// with internal/db.Connect, after internal/db.Migrate has applied the
// schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) SetOverride(ctx context.Context, tenantID string, o artifactgovernance.Override) (out artifactgovernance.Override, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		out, err = setOverride(ctx, tx, tenantID, o)
		return err
	})
	return out, err
}

// setOverride stores o under its canonical name and version, and removes the
// row of any other spelling of the same override, so there is one row per
// override.
func setOverride(ctx context.Context, db bun.IDB, tenantID string, o artifactgovernance.Override) (artifactgovernance.Override, error) {
	o.Name, o.Version = artifactgovernance.CanonicalKey(o.Ecosystem, o.Name, o.Version)
	row := &dbOverride{
		TenantID:  tenantID,
		Ecosystem: o.Ecosystem,
		Name:      o.Name,
		Version:   strPtr(o.Version),
		Decision:  o.Decision.String(),
		Reason:    o.Reason,
		SetBy:     strPtr(o.SetBy),

		Scope:               scopeOrAll(o.Scope),
		AcceptedAdvisoryIDs: acceptedIDs(o.AcceptedAdvisoryIDs),
		ExpiresAt:           o.ExpiresAt,
	}

	// "g" is the model's bun alias (see dbOverride's bun.BaseModel tag),
	// not the literal table name — same reasoning as
	// usage/postgres.Store.RecordRequest's ON CONFLICT clause in the
	// kurra repo.
	_, err := db.NewInsert().
		Model(row).
		On("CONFLICT (tenant_id, ecosystem, name, COALESCE(version, '')) DO UPDATE").
		Set("decision = EXCLUDED.decision").
		Set("reason = EXCLUDED.reason").
		Set("set_by = EXCLUDED.set_by").
		Set("set_at = now()").
		Set("scope = EXCLUDED.scope").
		Set("accepted_advisory_ids = EXCLUDED.accepted_advisory_ids").
		Set("expires_at = EXCLUDED.expires_at").
		Returning("*").
		Exec(ctx)
	if err != nil {
		return artifactgovernance.Override{}, err
	}
	if names, versions := artifactgovernance.Spellings(o.Ecosystem, o.Name, o.Version); len(names) > 1 || len(versions) > 1 {
		_, err = db.NewDelete().
			Model((*dbOverride)(nil)).
			Where("tenant_id = ?", tenantID).
			Where("ecosystem = ?", o.Ecosystem).
			Where("name IN (?)", bun.List(names)).
			Where("COALESCE(version, '') IN (?)", bun.List(versions)).
			Where("NOT (name = ? AND COALESCE(version, '') = ?)", names[0], versions[0]).
			Exec(ctx)
		if err != nil {
			return artifactgovernance.Override{}, err
		}
	}
	return row.toDomain(), nil
}

func (s *Store) ClearOverride(ctx context.Context, tenantID, ecosystem, name, version string) error {
	return clearOverride(ctx, s.db, tenantID, ecosystem, name, version)
}

// clearOverride removes the override of every spelling of (name, version).
func clearOverride(ctx context.Context, db bun.IDB, tenantID, ecosystem, name, version string) error {
	names, versions := artifactgovernance.Spellings(ecosystem, name, version)
	q := db.NewDelete().
		Model((*dbOverride)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", ecosystem).
		Where("name IN (?)", bun.List(names))
	if versions[0] == "" {
		q = q.Where("version IS NULL")
	} else {
		q = q.Where("version IN (?)", bun.List(versions))
	}
	_, err := q.Exec(ctx)
	return err
}

// ApplyBatch runs every op in one transaction; any error rolls all back.
func (s *Store) ApplyBatch(ctx context.Context, tenantID string, ops []artifactgovernance.BatchOp) ([]artifactgovernance.Override, error) {
	out := make([]artifactgovernance.Override, len(ops))
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for i, op := range ops {
			if op.Clear {
				if err := clearOverride(ctx, tx, tenantID, op.Override.Ecosystem, op.Override.Name, op.Override.Version); err != nil {
					return err
				}
				continue
			}
			o, err := setOverride(ctx, tx, tenantID, op.Override)
			if err != nil {
				return err
			}
			out[i] = o
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ListOverrides(ctx context.Context, tenantID string) ([]artifactgovernance.Override, error) {
	var rows []dbOverride
	if err := s.db.NewSelect().Model(&rows).Where("tenant_id = ?", tenantID).Order("set_at DESC").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]artifactgovernance.Override, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// escapeLike escapes LIKE metacharacters (backslash is Postgres's default
// escape character).
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListOverridesPage filters, sorts and keyset-pages. The order is always
// (sort key, id) in one direction, so the cursor (sort, key value, id)
// is stable under every sort; Limit 0 returns every match.
func (s *Store) ListOverridesPage(ctx context.Context, tenantID string, f artifactgovernance.ListFilter) (artifactgovernance.Page, error) {
	sortKey := f.Sort
	if sortKey == "" {
		sortKey = artifactgovernance.SortSetAt
	}
	col := "g.set_at"
	if sortKey == artifactgovernance.SortName {
		col = "g.name"
	}

	var cursorVals []string
	if f.Cursor != "" {
		fields, _, err := pagination.DecodeUUIDTiebreak(f.Cursor, 3)
		if err != nil || fields[0] != sortKey {
			return artifactgovernance.Page{}, pagination.ErrInvalidCursor
		}
		if sortKey == artifactgovernance.SortSetAt {
			if _, err := time.Parse(time.RFC3339Nano, fields[1]); err != nil {
				return artifactgovernance.Page{}, pagination.ErrInvalidCursor
			}
		}
		cursorVals = fields[1:]
	}

	var rows []dbOverride
	q := s.db.NewSelect().Model(&rows).
		ColumnExpr("g.*").
		ColumnExpr("u.email AS set_by_name").
		Join("LEFT JOIN users AS u ON u.id = g.set_by").
		Where("g.tenant_id = ?", tenantID)
	if len(f.Decisions) > 0 {
		ds := make([]string, len(f.Decisions))
		for i, d := range f.Decisions {
			ds[i] = d.String()
		}
		q = q.Where("g.decision IN (?)", bun.List(ds))
	}
	if len(f.Ecosystems) > 0 {
		q = q.Where("g.ecosystem IN (?)", bun.List(f.Ecosystems))
	}
	if f.Query != "" {
		pat := "%" + escapeLike(f.Query) + "%"
		q = q.Where("(g.name ILIKE ? OR g.reason ILIKE ?)", pat, pat)
	}
	if len(f.SetBy) > 0 {
		var ids []string
		automated := false
		for _, v := range f.SetBy {
			if v == artifactgovernance.SetByAutomated {
				automated = true
			} else {
				ids = append(ids, v)
			}
		}
		switch {
		case automated && len(ids) > 0:
			q = q.Where("(g.set_by IS NULL OR g.set_by IN (?))", bun.List(ids))
		case automated:
			q = q.Where("g.set_by IS NULL")
		default:
			q = q.Where("g.set_by IN (?)", bun.List(ids))
		}
	}

	total, err := q.Clone().Count(ctx)
	if err != nil {
		return artifactgovernance.Page{}, err
	}

	dir, op := "ASC", ">"
	if f.Desc {
		dir, op = "DESC", "<"
	}
	if cursorVals != nil {
		cast := "?"
		if sortKey == artifactgovernance.SortSetAt {
			cast = "?::timestamptz"
		}
		q = q.Where("("+col+", g.id) "+op+" ("+cast+", ?::uuid)", cursorVals[0], cursorVals[1])
	}
	q = q.OrderExpr(col + " " + dir + ", g.id " + dir)
	limit := 0
	if f.Limit > 0 {
		limit = pagination.BoundLimit(f.Limit, pagination.DefaultLimit, pagination.MaxLimit)
		q = q.Limit(limit + 1)
	}
	if err := q.Scan(ctx); err != nil {
		return artifactgovernance.Page{}, err
	}

	page := artifactgovernance.Page{Total: total}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		key := last.Name
		if sortKey == artifactgovernance.SortSetAt {
			key = last.SetAt.UTC().Format(time.RFC3339Nano)
		}
		page.HasMore = true
		page.NextCursor = pagination.Encode(sortKey, key, last.ID)
	}
	page.Rows = make([]artifactgovernance.Override, len(rows))
	for i, r := range rows {
		page.Rows[i] = r.toDomain()
	}
	return page, nil
}

// precedenceExpr is ResolveOverride's precedence, in SQL.
const precedenceExpr = `CASE
	WHEN version IS NOT NULL AND decision = 'block' THEN 0
	WHEN version IS NOT NULL AND scope = 'all' THEN 1
	WHEN version IS NULL AND decision = 'block' THEN 2
	WHEN version IS NOT NULL THEN 3
	ELSE 4 END`

// whereName limits q to the rows named by a spelling in names, canonical first,
// and the blocks artifactgovernance.BlockKey matches to it.
func whereName(q *bun.SelectQuery, ecosystem string, names []string) *bun.SelectQuery {
	key := artifactgovernance.BlockKey(ecosystem, names[0])
	base, _ := catalog.SplitEcosystem(ecosystem)
	switch base {
	case "go":
		return q.Where("(name IN (?) OR (decision = 'block' AND lower(name) = ?))", bun.List(names), key)
	case "cargo":
		return q.Where("(name IN (?) OR (decision = 'block' AND replace(lower(name), '_', '-') = ?))", bun.List(names), key)
	}
	return q.Where("name IN (?)", bun.List(names))
}

// GetOverride prefers an exact-version row over a whole-name (version NULL)
// one when both exist, and at equal specificity a block over an allow, then the
// newer row. An exception limited to one gate does not lift a block of the
// whole package, so that block comes before it. ResolveOverride makes the same
// choice in memory.
//
// A block also matches the other spellings artifactgovernance.BlockKey folds;
// an allow exception stays exact.
func (s *Store) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (artifactgovernance.Override, bool, error) {
	names, versions := artifactgovernance.Spellings(art.Ecosystem, art.Name, art.Version)
	row := new(dbOverride)
	q := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", artifactgovernance.StoredEcosystem(art.Ecosystem, art.Hosted))
	err := whereName(q, art.Ecosystem, names).
		Where("(version IN (?) OR version IS NULL)", bun.List(versions)).
		Where("(expires_at IS NULL OR expires_at > now())").
		OrderExpr(precedenceExpr + ", set_at DESC").
		Limit(1).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return artifactgovernance.Override{}, false, nil
	}
	if err != nil {
		return artifactgovernance.Override{}, false, err
	}
	return row.toDomain(), true, nil
}

// PackageOverrides implements artifactgovernance.PackageOverrideLister: the
// rows GetOverride chooses among for any version of the package, read once.
func (s *Store) PackageOverrides(ctx context.Context, tenantID, ecosystem, name string, hosted bool) ([]artifactgovernance.Override, error) {
	names, _ := artifactgovernance.Spellings(ecosystem, name, "")
	var rows []dbOverride
	q := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", artifactgovernance.StoredEcosystem(ecosystem, hosted))
	if err := whereName(q, ecosystem, names).Where("(expires_at IS NULL OR expires_at > now())").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]artifactgovernance.Override, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toDomain())
	}
	return out, nil
}

// EcosystemOverrides implements artifactgovernance.EcosystemOverrideLister:
// every unexpired override of the tenant's ecosystem, its hosted packages' or
// its mirrors', read once.
func (s *Store) EcosystemOverrides(ctx context.Context, tenantID, ecosystem string, hosted bool) ([]artifactgovernance.Override, error) {
	var rows []dbOverride
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("ecosystem = ?", artifactgovernance.StoredEcosystem(ecosystem, hosted)).
		Where("(expires_at IS NULL OR expires_at > now())").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]artifactgovernance.Override, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toDomain())
	}
	return out, nil
}

var (
	_ artifactgovernance.Store                   = (*Store)(nil)
	_ artifactgovernance.PackageOverrideLister   = (*Store)(nil)
	_ artifactgovernance.EcosystemOverrideLister = (*Store)(nil)
)
