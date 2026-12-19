// Package postgres is the PostgreSQL implementation of registries.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// Store implements registries.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db   *bun.DB
	base registries.BaseDomain
	// verifyNames is set when the deployment proves every custom hostname
	// outside the base domain before it reaches the store.
	verifyNames bool
}

// Option tunes New.
type Option func(*Store)

// WithVerifiedHostnames says the deployment verifies every custom hostname
// outside the base domain (KURRA_REGISTRY_HOSTNAME_VERIFY=cname) before
// claiming it, so the store stamps those hostnames as verified and the
// recheck job keeps them honest.
func WithVerifiedHostnames() Option { return func(s *Store) { s.verifyNames = true } }

// New wraps an already-connected, already-migrated database. base is the
// domain hostname-addressed registries are created under; the zero value
// disables creating them.
func New(database *bun.DB, base registries.BaseDomain, opts ...Option) *Store {
	s := &Store{db: database, base: base}
	for _, o := range opts {
		o(s)
	}
	return s
}

// verifies reports whether a custom hostname is stamped as verified when it
// is claimed: names under the base domain need no proof.
func (s *Store) verifies(host string) bool { return s.verifyNames && !s.base.Contains(host) }

// Create applies no plan limit: it is for seeding and tests. Request
// handlers use CreateWithinLimit.
func (s *Store) Create(ctx context.Context, r registries.Registry) (registries.Registry, error) {
	row, hosts, err := s.prepare(r)
	if err != nil {
		return registries.Registry{}, err
	}
	if row.UpstreamCredentialID == nil && hosts.none() {
		return insert(ctx, s.db, row, hosts)
	}
	// The credential's share lock must outlive the check, and a registry and
	// its hosts are written together, so this needs a transaction of its own.
	var out registries.Registry
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var err error
		out, err = insert(ctx, tx, row, hosts)
		return err
	})
	if err != nil {
		return registries.Registry{}, err
	}
	return out, nil
}

// limitResource is the ceiling a registry of kind counts against.
func limitResource(kind registries.Kind) planlimit.Resource {
	if kind == registries.KindHosted {
		return planlimit.HostedRegistries
	}
	return planlimit.Mirrors
}

func (s *Store) CreateWithinLimit(ctx context.Context, r registries.Registry, limit int) (registries.Registry, error) {
	row, hosts, err := s.prepare(r)
	if err != nil {
		return registries.Registry{}, err
	}
	var out registries.Registry
	err = planlimit.Insert(ctx, s.db,
		planlimit.Claim{Resource: limitResource(r.Kind), Scope: r.TenantID, Limit: limit},
		func(ctx context.Context, q bun.IDB) (int, error) {
			return countActive(ctx, q, r.TenantID, r.Kind)
		},
		func(ctx context.Context, tx bun.Tx) error {
			var err error
			out, err = insert(ctx, tx, row, hosts)
			return err
		})
	if err != nil {
		return registries.Registry{}, err
	}
	return out, nil
}

// hostPlan is the hosts a new registry is written with: the platform host
// always, and the custom one that becomes the primary when asked for. Both
// are empty for a path-addressed registry.
type hostPlan struct {
	platform, custom string
	// customReserved is true for a custom host under the base domain.
	customReserved bool
	// customVerified stamps the custom host as verified.
	customVerified bool
}

func (h hostPlan) none() bool { return h.platform == "" }

// prepare validates r and builds its row. It does no database access, so it
// is safe to call before a transaction opens.
func (s *Store) prepare(r registries.Registry) (*dbRegistry, hostPlan, error) {
	addressing, ok := registries.AddressingFor(r.Ecosystem, r.Settings)
	if !ok {
		return nil, hostPlan{}, fmt.Errorf("%w: unknown ecosystem %q", registries.ErrInvalid, r.Ecosystem)
	}
	switch r.Kind {
	case registries.KindMirror:
		if r.UpstreamURL == "" {
			return nil, hostPlan{}, fmt.Errorf("%w: a mirror needs an upstream url", registries.ErrInvalid)
		}
	case registries.KindHosted:
		if r.UpstreamURL != "" || r.UpstreamCredentialID != "" {
			return nil, hostPlan{}, fmt.Errorf("%w: a hosted registry has no upstream", registries.ErrInvalid)
		}
	default:
		return nil, hostPlan{}, fmt.Errorf("%w: unknown kind %q", registries.ErrInvalid, r.Kind)
	}
	if !registries.KindAllowed(r.Ecosystem, r.Kind) {
		return nil, hostPlan{}, fmt.Errorf("%w: %s registries can only be mirrors", registries.ErrInvalid, r.Ecosystem)
	}
	if r.Kind == registries.KindMirror && !registries.UpstreamAllowed(r.Ecosystem, r.UpstreamURL) {
		pinned, _ := registries.PinnedUpstream(r.Ecosystem)
		return nil, hostPlan{}, fmt.Errorf("%w: %s registries can only mirror %s", registries.ErrInvalid, r.Ecosystem, pinned)
	}
	r.UpstreamURL = registries.NormalizeUpstream(r.Ecosystem, r.UpstreamURL)
	if err := registries.ValidateSlugFor(addressing, r.Slug); err != nil {
		return nil, hostPlan{}, err
	}
	if err := registries.ValidateEcosystemSlug(r.Ecosystem, r.Slug); err != nil {
		return nil, hostPlan{}, err
	}
	r.Hostname = ""
	var hosts hostPlan
	switch {
	case addressing == registries.AddressingHostname:
		host, err := s.base.Hostname(r.Slug)
		if err != nil {
			return nil, hostPlan{}, err
		}
		hosts.platform, r.Hostname = host, host
		if r.CustomHostname != "" {
			custom, err := registries.ValidateCustomHostname(r.CustomHostname, s.base)
			if err != nil {
				return nil, hostPlan{}, err
			}
			if custom != host {
				hosts.custom, r.Hostname = custom, custom
				hosts.customReserved = s.base.Contains(custom)
				hosts.customVerified = s.verifies(custom)
			}
		}
	case r.CustomHostname != "":
		return nil, hostPlan{}, fmt.Errorf("%w: only a hostname-addressed registry has a hostname", registries.ErrInvalid)
	}

	if r.RetentionDays == 0 {
		r.RetentionDays = registries.DefaultRetentionDays
	}
	if err := registries.ValidateRetentionDays(r.RetentionDays); err != nil {
		return nil, hostPlan{}, err
	}

	// Strict mode starts on for a hosted registry and does not exist for a
	// mirror.
	var strict *bool
	if r.Kind == registries.KindHosted {
		on := true
		if r.StrictMode != nil {
			on = *r.StrictMode
		}
		strict = &on
	}

	return &dbRegistry{
		StrictMode:           strict,
		SeedKey:              strPtr(r.SeedKey),
		RetentionDays:        r.RetentionDays,
		TenantID:             r.TenantID,
		Ecosystem:            r.Ecosystem,
		Kind:                 string(r.Kind),
		Addressing:           string(addressing),
		Slug:                 r.Slug,
		DisplayName:          r.DisplayName,
		Hostname:             strPtr(r.Hostname),
		Settings:             settingsOrEmpty(r.Settings),
		UpstreamURL:          strPtr(r.UpstreamURL),
		UpstreamCredentialID: strPtr(r.UpstreamCredentialID),
	}, hosts, nil
}

// requireBound takes a share lock on the credential row, which serialises
// with a change of its allowed upstreams (that update locks the row
// exclusively), and refuses an upstream url outside them. It must run in the
// transaction that writes the registry.
func requireBound(ctx context.Context, idb bun.IDB, tenantID, credentialID, upstreamURL string) error {
	var allowed []string
	err := idb.NewSelect().TableExpr("registry_credentials").Column("allowed_upstreams").
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", credentialID, tenantID).
		For("SHARE").Scan(ctx, pgdialect.Array(&allowed))
	if errors.Is(err, sql.ErrNoRows) || isPgError(err, "22P02") {
		return fmt.Errorf("%w: unknown upstream credential", registries.ErrInvalid)
	}
	if err != nil {
		return err
	}
	if !upstreamcred.BoundTo(allowed, upstreamURL) {
		return registries.ErrCredentialNotBound
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// insert writes row on any db handle, so a caller can run it inside a
// transaction of its own. A row that names a credential must be written
// inside a transaction: the credential binding is checked under a lock, and
// so is a row with hosts, which are written after it.
func insert(ctx context.Context, idb bun.IDB, row *dbRegistry, hosts hostPlan) (registries.Registry, error) {
	if row.UpstreamCredentialID != nil {
		if err := requireBound(ctx, idb, row.TenantID, *row.UpstreamCredentialID, deref(row.UpstreamURL)); err != nil {
			return registries.Registry{}, err
		}
	}
	if _, err := idb.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		switch {
		case isPgError(err, "23505"):
			return registries.Registry{}, registries.ErrConflict
		case isPgError(err, "23514"):
			return registries.Registry{}, fmt.Errorf("%w: %v", registries.ErrInvalid, err)
		case isPgError(err, "23503"):
			return registries.Registry{}, fmt.Errorf("%w: unknown upstream credential", registries.ErrInvalid)
		}
		return registries.Registry{}, err
	}
	if err := insertHostnames(ctx, idb, row, hosts); err != nil {
		return registries.Registry{}, err
	}
	return row.toDomain(), nil
}

// notUUID reports an id that is not a UUID, which names no registry, the same
// as one nothing has.
func notUUID(id string) bool {
	_, err := uuid.Parse(id)
	return err != nil
}

func (s *Store) Get(ctx context.Context, tenantID, id string) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	return s.one(ctx, "id = ? AND tenant_id = ?", id, tenantID)
}

func (s *Store) GetBySlug(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (registries.Registry, error) {
	return s.one(ctx, "tenant_id = ? AND ecosystem = ? AND slug = ?", tenantID, ecosystem, slug)
}

func (s *Store) GetByHostname(ctx context.Context, hostname string) (registries.Registry, error) {
	return s.one(ctx, hostnameWhere, hostname)
}

func (s *Store) FindBySlug(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, slug string) (registries.Registry, error) {
	return s.find(ctx, false, "tenant_id = ? AND ecosystem = ? AND slug = ?", tenantID, ecosystem, slug)
}

func (s *Store) FindByHostname(ctx context.Context, hostname string) (registries.Registry, error) {
	return s.find(ctx, false, hostnameWhere, hostname)
}

func (s *Store) GetAny(ctx context.Context, tenantID, id string) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	return s.find(ctx, false, "id = ? AND tenant_id = ?", id, tenantID)
}

func (s *Store) one(ctx context.Context, where string, args ...any) (registries.Registry, error) {
	return s.find(ctx, true, where, args...)
}

func (s *Store) find(ctx context.Context, liveOnly bool, where string, args ...any) (registries.Registry, error) {
	row := new(dbRegistry)
	q := s.db.NewSelect().Model(row).
		ColumnExpr("r.*").
		ColumnExpr("EXISTS (SELECT 1 FROM tenants t WHERE t.id = r.tenant_id AND t.deleted_at IS NOT NULL) AS tenant_removed").
		Where(where, args...)
	if liveOnly {
		q = q.Where("deleted_at IS NULL")
	}
	err := q.Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return registries.Registry{}, registries.ErrNotFound
	}
	if err != nil {
		return registries.Registry{}, err
	}
	return row.toDomain(), nil
}

// ListIDs returns the id of every registry of the tenant, whatever its state.
func (s *Store) ListIDs(ctx context.Context, tenantID string) ([]string, error) {
	var ids []string
	err := s.db.NewSelect().Model((*dbRegistry)(nil)).
		Column("id").
		Where("tenant_id = ?", tenantID).
		Scan(ctx, &ids)
	return ids, err
}

func (s *Store) ListSeedKeys(ctx context.Context, tenantID string) ([]string, error) {
	var keys []string
	err := s.db.NewSelect().Model((*dbRegistry)(nil)).
		Column("seed_key").
		Where("tenant_id = ? AND seed_key IS NOT NULL", tenantID).
		Scan(ctx, &keys)
	return keys, err
}

// ListSeedCandidateTenants returns up to limit ids of live tenants after
// the given id, in id order, for the startup backfill to page through.
func (s *Store) ListSeedCandidateTenants(ctx context.Context, afterID string, limit int) ([]string, error) {
	q := s.db.NewSelect().TableExpr("tenants").Column("id").Where("deleted_at IS NULL")
	if afterID != "" {
		q = q.Where("id > ?", afterID)
	}
	var ids []string
	err := q.OrderExpr("id ASC").Limit(limit).Scan(ctx, &ids)
	return ids, err
}

func (s *Store) CountMirrors(ctx context.Context, tenantID string) (int, error) {
	return s.CountActive(ctx, tenantID, registries.KindMirror)
}

func (s *Store) CountActive(ctx context.Context, tenantID string, kind registries.Kind) (int, error) {
	return countActive(ctx, s.db, tenantID, kind)
}

// countActive is the count a kind's ceiling applies to: seeded rows
// included.
func countActive(ctx context.Context, q bun.IDB, tenantID string, kind registries.Kind) (int, error) {
	return q.NewSelect().Model((*dbRegistry)(nil)).
		Where("tenant_id = ? AND kind = ? AND state = ?", tenantID, string(kind), string(registries.StateActive)).
		Count(ctx)
}

func (s *Store) List(ctx context.Context, tenantID string, filter registries.ListFilter) (registries.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	state := filter.State
	if state == "" {
		state = registries.StateActive
	}
	q := s.db.NewSelect().Model((*dbRegistry)(nil)).Where("tenant_id = ? AND state = ?", tenantID, string(state))
	if filter.Ecosystem != "" {
		q = q.Where("ecosystem = ?", filter.Ecosystem)
	}
	if filter.Kind != "" {
		q = q.Where("kind = ?", string(filter.Kind))
	}
	if filter.UpstreamCredentialID != "" {
		q = q.Where("upstream_credential_id = ?", filter.UpstreamCredentialID)
	}
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return registries.Page{}, fmt.Errorf("registries: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return registries.Page{}, fmt.Errorf("registries: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbRegistry
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return registries.Page{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := registries.Page{Records: make([]registries.Registry, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

func (s *Store) Update(ctx context.Context, tenantID, id string, u registries.Update) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	var out registries.Registry
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}

		if u.DisplayName != nil {
			row.DisplayName = *u.DisplayName
		}
		if u.Settings != nil {
			addressing, _ := registries.AddressingFor(row.Ecosystem, u.Settings)
			if string(addressing) != row.Addressing {
				return registries.ErrAddressingChange
			}
			row.Settings = u.Settings
		}
		if u.UpstreamURL != nil || u.UpstreamCredentialID != nil {
			if row.Kind != string(registries.KindMirror) {
				return fmt.Errorf("%w: a hosted registry has no upstream", registries.ErrInvalid)
			}
			if u.UpstreamURL != nil {
				if *u.UpstreamURL == "" {
					return fmt.Errorf("%w: a mirror needs an upstream url", registries.ErrInvalid)
				}
				eco := row.Ecosystem
				if !registries.UpstreamAllowed(eco, *u.UpstreamURL) {
					pinned, _ := registries.PinnedUpstream(eco)
					return fmt.Errorf("%w: %s registries can only mirror %s", registries.ErrInvalid, eco, pinned)
				}
				normalized := registries.NormalizeUpstream(eco, *u.UpstreamURL)
				row.UpstreamURL = &normalized
			}
			if u.UpstreamCredentialID != nil {
				row.UpstreamCredentialID = strPtr(*u.UpstreamCredentialID)
			}
		}
		if u.RetentionDays != nil {
			if err := registries.ValidateRetentionDays(*u.RetentionDays); err != nil {
				return err
			}
			row.RetentionDays = *u.RetentionDays
		}
		if u.StrictMode != nil {
			if row.Kind != string(registries.KindHosted) {
				return fmt.Errorf("%w: strict mode applies to hosted registries only", registries.ErrInvalid)
			}
			row.StrictMode = u.StrictMode
		}
		row.UpdatedAt = time.Now()

		if row.UpstreamCredentialID != nil && (u.UpstreamURL != nil || u.UpstreamCredentialID != nil) {
			if err := requireBound(ctx, tx, tenantID, *row.UpstreamCredentialID, deref(row.UpstreamURL)); err != nil {
				return err
			}
		}

		if _, err := tx.NewUpdate().Model(row).
			Column("display_name", "settings", "upstream_url", "upstream_credential_id", "retention_days", "strict_mode", "updated_at").
			WherePK().Returning("*").Exec(ctx); err != nil {
			if isPgError(err, "23503") {
				return fmt.Errorf("%w: unknown upstream credential", registries.ErrInvalid)
			}
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) Remove(ctx context.Context, tenantID, id string) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	row := new(dbRegistry)
	res, err := s.db.NewUpdate().Model(row).
		Set("state = ?", string(registries.StateRemoved)).
		Set("deleted_at = now()").
		Set("updated_at = now()").
		Where("id = ? AND tenant_id = ? AND state = ?", id, tenantID, string(registries.StateActive)).
		Returning("*").Exec(ctx)
	if err != nil {
		return registries.Registry{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Nothing matched: absent, another tenant's, or not active.
		if _, err := s.GetAny(ctx, tenantID, id); err != nil {
			return registries.Registry{}, err
		}
		return registries.Registry{}, registries.ErrState
	}
	return row.toDomain(), nil
}

// Restore applies no plan limit; request handlers use RestoreWithinLimit.
func (s *Store) Restore(ctx context.Context, tenantID, id string, now time.Time) (registries.Registry, error) {
	return s.RestoreWithinLimit(ctx, tenantID, id, now, 0)
}

// RestoreWithinLimit takes the tenant's mirror lock before the row lock when
// a limit applies. A restore past retention is refused as such before the
// limit is considered.
func (s *Store) RestoreWithinLimit(ctx context.Context, tenantID, id string, now time.Time, limit int) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	var out registries.Registry
	err := s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context, tx bun.Tx) error {
		if limit > 0 {
			// The kind never changes, so it can be read before the lock that
			// depends on it.
			var kind string
			err := tx.NewSelect().Model((*dbRegistry)(nil)).Column("kind").
				Where("id = ? AND tenant_id = ?", id, tenantID).Scan(ctx, &kind)
			if errors.Is(err, sql.ErrNoRows) {
				return registries.ErrNotFound
			}
			if err != nil {
				return err
			}
			if err := planlimit.Lock(ctx, tx, limitResource(registries.Kind(kind)), tenantID); err != nil {
				return err
			}
		}
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ? AND tenant_id = ?", id, tenantID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		if row.State != string(registries.StateRemoved) {
			return registries.ErrState
		}
		if registries.PastRetention(row.toDomain(), now) {
			return registries.ErrRetentionExpired
		}
		if limit > 0 {
			kind := registries.Kind(row.Kind)
			claim := planlimit.Claim{Resource: limitResource(kind), Scope: tenantID, Limit: limit}
			if err := planlimit.Check(ctx, tx, claim, func(ctx context.Context, q bun.IDB) (int, error) {
				return countActive(ctx, q, tenantID, kind)
			}); err != nil {
				return err
			}
		}
		row.State = string(registries.StateActive)
		row.DeletedAt = nil
		row.UpdatedAt = time.Now()
		if _, err := tx.NewUpdate().Model(row).
			Column("state", "deleted_at", "updated_at").WherePK().Returning("*").Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) MarkPurged(ctx context.Context, tenantID, id string) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	var out registries.Registry
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ? AND tenant_id = ?", id, tenantID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		switch registries.State(row.State) {
		case registries.StatePurged:
			out = row.toDomain()
			return nil
		case registries.StateRemoved:
		default:
			return registries.ErrState
		}
		now := time.Now()
		row.State, row.PurgedAt, row.UpdatedAt = string(registries.StatePurged), &now, now
		if _, err := tx.NewUpdate().Model(row).
			Column("state", "purged_at", "updated_at").WherePK().Returning("*").Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) MarkContentDeleted(ctx context.Context, tenantID, id string) (registries.Registry, error) {
	if notUUID(id) {
		return registries.Registry{}, registries.ErrNotFound
	}
	var out registries.Registry
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ? AND tenant_id = ?", id, tenantID).For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		if registries.State(row.State) != registries.StatePurged {
			return registries.ErrState
		}
		if row.ContentDeletedAt == nil {
			now := time.Now()
			row.ContentDeletedAt, row.UpdatedAt = &now, now
			if _, err := tx.NewUpdate().Model(row).
				Column("content_deleted_at", "updated_at").WherePK().Returning("*").Exec(ctx); err != nil {
				return err
			}
		}
		out = row.toDomain()
		return nil
	})
	return out, err
}

func (s *Store) ListPurgeDue(ctx context.Context, now time.Time, limit int) ([]registries.Registry, error) {
	if limit <= 0 {
		return nil, nil
	}
	var rows []dbRegistry
	err := s.db.NewSelect().Model(&rows).
		Where(`(state = 'removed' AND deleted_at + retention_days * interval '1 day' <= ?)
			OR (state = 'purged' AND content_deleted_at IS NULL)`, now).
		OrderExpr("random()").Limit(limit).Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]registries.Registry, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

var _ registries.Store = (*Store)(nil)
