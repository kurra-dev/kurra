// Package postgres is the PostgreSQL implementation of upstreamcred.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// Store implements upstreamcred.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB

	// lastMarked debounces MarkUsed: credential id -> time.Time of the last
	// write attempt on this instance.
	lastMarked sync.Map

	resolved resolveCache
}

// markUsedInterval is the debounce window for last_used_at, in memory and in
// the UPDATE's own condition.
const markUsedInterval = time.Minute

// markUsedTimeout bounds the best-effort write.
const markUsedTimeout = 3 * time.Second

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB, opts ...Option) *Store {
	s := &Store{db: database, resolved: newResolveCache()}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *Store) Create(ctx context.Context, tenantID string, in upstreamcred.New) (upstreamcred.Credential, error) {
	if err := upstreamcred.Validate(in.Name, in.Description, in.Scheme, in.Username); err != nil {
		return upstreamcred.Credential{}, err
	}
	if err := upstreamcred.ValidateSecret(in.Secret); err != nil {
		return upstreamcred.Credential{}, err
	}
	allowed, err := upstreamcred.NormalizeAllowed(in.AllowedUpstreams)
	if err != nil {
		return upstreamcred.Credential{}, err
	}
	if in.UpstreamRateLimit != nil {
		if err := in.UpstreamRateLimit.Validate(); err != nil {
			return upstreamcred.Credential{}, err
		}
	}
	ciphertext, err := credential.Seal(in.Secret)
	if err != nil {
		return upstreamcred.Credential{}, err
	}

	row := &dbCredential{
		TenantID:         tenantID,
		Name:             in.Name,
		Description:      in.Description,
		Scheme:           in.Scheme,
		Username:         in.Username,
		SecretCiphertext: ciphertext,
		AllowedUpstreams: allowed,
	}
	row.RateLimit, row.RateBurst = rateLimitColumns(in.UpstreamRateLimit)
	if _, err := s.db.NewInsert().Model(row).Returning(strings.Join(metaColumns, ", ")).Exec(ctx); err != nil {
		if isPgError(err, "23505") {
			return upstreamcred.Credential{}, upstreamcred.ErrNameTaken
		}
		return upstreamcred.Credential{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) Get(ctx context.Context, tenantID, id string) (upstreamcred.Credential, error) {
	row := new(dbCredential)
	err := s.db.NewSelect().Model(row).Column(metaColumns...).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
		return upstreamcred.Credential{}, upstreamcred.ErrNotFound
	}
	if err != nil {
		return upstreamcred.Credential{}, err
	}
	out := row.toDomain()
	if err := s.attachUsage(ctx, tenantID, []*upstreamcred.Credential{&out}); err != nil {
		return upstreamcred.Credential{}, err
	}
	return out, nil
}

// attachUsage fills Registries and UsedByCount of every credential with one
// query, whatever the number of credentials. Removed and purged registries
// are included: they still block a delete.
func (s *Store) attachUsage(ctx context.Context, tenantID string, creds []*upstreamcred.Credential) error {
	if len(creds) == 0 {
		return nil
	}
	ids := make([]string, len(creds))
	byID := make(map[string]*upstreamcred.Credential, len(creds))
	for i, c := range creds {
		ids[i] = c.ID
		byID[c.ID] = c
	}
	var rows []struct {
		CredentialID string `bun:"upstream_credential_id"`
		ID           string `bun:"id"`
		State        string `bun:"state"`
	}
	if err := s.db.NewSelect().Table("registries").
		Column("upstream_credential_id", "id", "state").
		Where("tenant_id = ? AND upstream_credential_id IN (?)", tenantID, bun.List(ids)).
		OrderExpr("created_at, id").Scan(ctx, &rows); err != nil {
		return err
	}
	for _, r := range rows {
		c := byID[r.CredentialID]
		c.Registries = append(c.Registries, upstreamcred.RegistryRef{ID: r.ID, State: r.State})
	}
	for _, c := range creds {
		c.UsedByCount = upstreamcred.CountUsed(c.Registries)
	}
	return nil
}

// MarkUsed implements upstreamcred.UsageRecorder. The hot path costs one
// sync.Map lookup; at most once a minute per credential per instance it
// starts a goroutine that runs a conditional UPDATE, which is a no-op row
// visit when another instance wrote within the minute. Failures are logged
// at debug level and otherwise ignored.
func (s *Store) MarkUsed(tenantID, id string) {
	now := time.Now()
	if prev, ok := s.lastMarked.Load(id); ok && now.Sub(prev.(time.Time)) < markUsedInterval {
		return
	}
	s.lastMarked.Store(id, now)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), markUsedTimeout)
		defer cancel()
		if err := s.writeLastUsed(ctx, tenantID, id); err != nil {
			slog.DebugContext(ctx, "upstream credential last_used_at write failed", "error", err)
		}
	}()
}

// writeLastUsed sets last_used_at unless it was set within the debounce
// window. It does not touch updated_at.
func (s *Store) writeLastUsed(ctx context.Context, tenantID, id string) error {
	_, err := s.db.NewUpdate().Model((*dbCredential)(nil)).
		Set("last_used_at = now()").
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
		Where("last_used_at IS NULL OR last_used_at < now() - interval '1 minute'").
		Exec(ctx)
	return err
}

// Resolve reads through a short-lived cache of the sealed row; see
// DefaultResolveTTL.
func (s *Store) Resolve(ctx context.Context, tenantID, id string) (upstreamcred.Resolved, error) {
	row, err := s.resolved.get(ctx, tenantID, id, s.loadResolved)
	if err != nil {
		return upstreamcred.Resolved{}, err
	}
	return row.toResolved()
}

func (s *Store) loadResolved(ctx context.Context, tenantID, id string) (dbCredential, error) {
	row := new(dbCredential)
	err := s.db.NewSelect().Model(row).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
		return dbCredential{}, upstreamcred.ErrNotFound
	}
	if err != nil {
		return dbCredential{}, err
	}
	return *row, nil
}

// likeEscaper escapes the LIKE metacharacters for ESCAPE '!'.
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// filtered applies the tenant scope and the q/scheme filters, not the cursor.
func filtered(q *bun.SelectQuery, tenantID string, filter upstreamcred.ListFilter) *bun.SelectQuery {
	q = q.Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
	if term := strings.TrimSpace(filter.Q); term != "" {
		pattern := "%" + likeEscaper.Replace(term) + "%"
		q = q.Where("(name ILIKE ? ESCAPE '!' OR description ILIKE ? ESCAPE '!')", pattern, pattern)
	}
	if len(filter.Schemes) > 0 {
		q = q.Where("scheme IN (?)", bun.List(filter.Schemes))
	}
	return q
}

// List keyset-paginates by (name, id); names are unique among live
// credentials of a tenant, the id is the tie-breaker the cursor carries.
func (s *Store) List(ctx context.Context, tenantID string, filter upstreamcred.ListFilter) (upstreamcred.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	if filter.All {
		limit = upstreamcred.AllCap
	}

	q := filtered(s.db.NewSelect().Model((*dbCredential)(nil)).Column(metaColumns...), tenantID, filter)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return upstreamcred.Page{}, fmt.Errorf("upstreamcred: %w", err)
		}
		q = q.Where("(name, id) > (?, ?)", fields[0], id)
	}

	var rows []dbCredential
	if err := q.OrderExpr("name ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return upstreamcred.Page{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	total, err := filtered(s.db.NewSelect().Model((*dbCredential)(nil)), tenantID, filter).Count(ctx)
	if err != nil {
		return upstreamcred.Page{}, err
	}

	page := upstreamcred.Page{Records: make([]upstreamcred.Credential, len(rows)), HasMore: hasMore, Total: total}
	refs := make([]*upstreamcred.Credential, len(rows))
	for i, r := range rows {
		page.Records[i] = r.toDomain()
		refs[i] = &page.Records[i]
	}
	if err := s.attachUsage(ctx, tenantID, refs); err != nil {
		return upstreamcred.Page{}, err
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.Name, last.ID)
	}
	return page, nil
}

func (s *Store) Update(ctx context.Context, tenantID, id string, u upstreamcred.Update) (upstreamcred.Credential, error) {
	// After the write, whatever its outcome: a failed commit may have applied.
	defer s.resolved.invalidate(tenantID)
	if u.Secret != nil {
		if err := upstreamcred.ValidateSecret(*u.Secret); err != nil {
			return upstreamcred.Credential{}, err
		}
	}
	var out upstreamcred.Credential
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbCredential)
		err := tx.NewSelect().Model(row).Column(metaColumns...).
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
			return upstreamcred.ErrNotFound
		}
		if err != nil {
			return err
		}

		if u.Name != nil {
			row.Name = *u.Name
		}
		if u.Description != nil {
			row.Description = *u.Description
		}
		if u.Scheme != nil {
			row.Scheme = *u.Scheme
		}
		if u.Username != nil {
			row.Username = *u.Username
		}
		if err := upstreamcred.Validate(row.Name, row.Description, row.Scheme, row.Username); err != nil {
			return err
		}
		now := time.Now()
		row.UpdatedAt = now

		cols := []string{"name", "description", "scheme", "username", "updated_at"}
		if u.UpstreamRateLimit != nil {
			if u.UpstreamRateLimit.RequestsPerSecond != 0 {
				if err := u.UpstreamRateLimit.Validate(); err != nil {
					return err
				}
			}
			row.RateLimit, row.RateBurst = rateLimitColumns(u.UpstreamRateLimit)
			cols = append(cols, "upstream_rate_limit", "upstream_rate_burst")
		}
		if u.AllowedUpstreams != nil {
			next, err := upstreamcred.NormalizeAllowed(*u.AllowedUpstreams)
			if err != nil {
				return err
			}
			if !upstreamcred.SameAllowed(next, row.AllowedUpstreams) {
				// Only removing destinations needs no secret: it cannot send
				// the secret anywhere new. Adding or replacing one does, so a
				// principal that never held the secret cannot aim it elsewhere.
				if upstreamcred.Widens(row.AllowedUpstreams, next) && u.Secret == nil {
					return &upstreamcred.InvalidError{Field: "secret", Message: "is required when allowed_upstreams is widened"}
				}
				if err := requireRegistriesWithin(ctx, tx, tenantID, id, next); err != nil {
					return err
				}
				row.AllowedUpstreams = next
				cols = append(cols, "allowed_upstreams")
			}
		}
		if u.Secret != nil {
			ciphertext, err := credential.Seal(*u.Secret)
			if err != nil {
				return err
			}
			row.SecretCiphertext = ciphertext
			row.SecretRotatedAt = now
			cols = append(cols, "secret_ciphertext", "secret_rotated_at")
		}
		if _, err := tx.NewUpdate().Model(row).Column(cols...).WherePK().Returning(strings.Join(metaColumns, ", ")).Exec(ctx); err != nil {
			if isPgError(err, "23505") {
				return upstreamcred.ErrNameTaken
			}
			return err
		}
		out = row.toDomain()
		return nil
	})
	if err != nil {
		return upstreamcred.Credential{}, err
	}
	if err := s.attachUsage(ctx, tenantID, []*upstreamcred.Credential{&out}); err != nil {
		return upstreamcred.Credential{}, err
	}
	return out, nil
}

// requireRegistriesWithin returns *BindingInUseError when a registry in any
// state (removed ones come back on restore) references the credential from
// an upstream outside allowed. The credential row is locked by the caller.
func requireRegistriesWithin(ctx context.Context, tx bun.Tx, tenantID, id string, allowed []string) error {
	var regs []struct {
		ID          string  `bun:"id"`
		UpstreamURL *string `bun:"upstream_url"`
	}
	if err := tx.NewSelect().Table("registries").Column("id", "upstream_url").
		Where("tenant_id = ? AND upstream_credential_id = ?", tenantID, id).
		OrderExpr("created_at, id").Scan(ctx, &regs); err != nil {
		return err
	}
	var outside []string
	for _, r := range regs {
		if r.UpstreamURL == nil || !upstreamcred.BoundTo(allowed, *r.UpstreamURL) {
			outside = append(outside, r.ID)
		}
	}
	if len(outside) > 0 {
		return &upstreamcred.BindingInUseError{RegistryIDs: outside}
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, tenantID, id string) error {
	defer s.resolved.invalidate(tenantID)
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The row lock serialises with a registry being pointed at this
		// credential: the database trigger takes a share lock on the row.
		row := new(dbCredential)
		err := tx.NewSelect().Model(row).Column("id").
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) || isInvalidUUID(err) {
			return upstreamcred.ErrNotFound
		}
		if err != nil {
			return err
		}

		// Removed registries count too: restoring one must not find its
		// credential gone.
		var ids []string
		if err := tx.NewSelect().Table("registries").Column("id").
			Where("tenant_id = ? AND upstream_credential_id = ?", tenantID, id).
			OrderExpr("created_at, id").Scan(ctx, &ids); err != nil {
			return err
		}
		if len(ids) > 0 {
			return &upstreamcred.InUseError{RegistryIDs: ids}
		}

		_, err = tx.NewUpdate().Model((*dbCredential)(nil)).
			Set("deleted_at = now()").
			Set("updated_at = now()").
			Set("secret_ciphertext = ''::bytea").
			Where("id = ?", id).Exec(ctx)
		return err
	})
}

func isPgError(err error, code string) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == code
}

// isInvalidUUID reports a malformed id (22P02): a path parameter that is not
// a uuid names nothing.
func isInvalidUUID(err error) bool { return isPgError(err, "22P02") }

var (
	_ upstreamcred.Store         = (*Store)(nil)
	_ upstreamcred.UsageRecorder = (*Store)(nil)
)
