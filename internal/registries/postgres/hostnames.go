package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// dbHostname is one row of registry_hostnames.
type dbHostname struct {
	bun.BaseModel `bun:"table:registry_hostnames,alias:h"`

	Hostname           string     `bun:"hostname,pk"`
	RegistryID         string     `bun:"registry_id,type:uuid,notnull"`
	TenantID           string     `bun:"tenant_id,type:uuid,notnull"`
	Kind               string     `bun:"kind,notnull"`
	IsPrimary          bool       `bun:"is_primary,notnull"`
	VerifiedAt         *time.Time `bun:"verified_at"`
	VerifyFailingSince *time.Time `bun:"verify_failing_since"`
	ReleasedAt         *time.Time `bun:"released_at"`
	CreatedAt          time.Time  `bun:"created_at,notnull,default:now()"`
}

func (h dbHostname) toDomain() registries.RegistryHostname {
	return registries.RegistryHostname{
		Hostname:           h.Hostname,
		Kind:               registries.HostnameKind(h.Kind),
		Primary:            h.IsPrimary,
		CreatedAt:          h.CreatedAt,
		VerifiedAt:         h.VerifiedAt,
		VerifyFailingSince: h.VerifyFailingSince,
	}
}

// hostnameWhere finds the registry a host belongs to, whichever of its hosts
// it is. A released host no longer serves.
const hostnameWhere = "id IN (SELECT registry_id FROM registry_hostnames WHERE hostname = ? AND released_at IS NULL)"

// insertHostnames writes the hosts of a registry just inserted. A clash on
// the platform host means the slug is taken (another registry's custom host
// can hold the name, or another organization once did); a clash on the custom
// host means that host is.
func insertHostnames(ctx context.Context, idb bun.IDB, row *dbRegistry, hosts hostPlan) error {
	if hosts.none() {
		return nil
	}
	platform := &dbHostname{
		Hostname: hosts.platform, RegistryID: row.ID, TenantID: row.TenantID,
		Kind: string(registries.HostnamePlatform), IsPrimary: hosts.custom == "",
	}
	if _, err := idb.NewInsert().Model(platform).Exec(ctx); err != nil {
		if isPgError(err, "23505") {
			return registries.ErrConflict
		}
		return err
	}
	if hosts.custom == "" {
		return nil
	}
	if err := claimCustom(ctx, idb, row, hosts.custom, hosts.customReserved, hosts.customVerified); err != nil {
		return err
	}
	_, err := idb.NewUpdate().Model((*dbHostname)(nil)).
		Set("is_primary = true").Where("hostname = ?", hosts.custom).Exec(ctx)
	return err
}

// claimCustom makes the registry hold host as a custom host that is not yet
// primary. The host is a free name, or a host the tenant released under the
// base domain, which stays the tenant's. Anything else is ErrHostnameInUse.
// reserved is for a host under the base domain, which is kept for the tenant's
// organization from then on; a host elsewhere needs proof of its DNS each time.
// verified stamps the host as proven to belong to the tenant, which is what
// makes the recheck job look at it.
func claimCustom(ctx context.Context, idb bun.IDB, row *dbRegistry, host string, reserved, verified bool) error {
	if reserved {
		if _, err := idb.NewRaw("SELECT reserve_registry_hostname(?, ?)", host, row.TenantID).Exec(ctx); err != nil {
			if isPgError(err, "23505") {
				return registries.ErrHostnameInUse
			}
			return err
		}
	}
	add := &dbHostname{
		Hostname: host, RegistryID: row.ID, TenantID: row.TenantID,
		Kind: string(registries.HostnameCustom),
	}
	if verified {
		now := time.Now()
		add.VerifiedAt = &now
	}
	res, err := idb.NewInsert().Model(add).On("CONFLICT (hostname) DO UPDATE").
		Set("registry_id = EXCLUDED.registry_id, released_at = NULL, verified_at = EXCLUDED.verified_at, verify_failing_since = NULL").
		Where("h.released_at IS NOT NULL AND h.tenant_id = EXCLUDED.tenant_id").
		Exec(ctx)
	if err != nil {
		if isPgError(err, "23505") {
			return registries.ErrHostnameInUse
		}
		return err
	}
	// The conflict clause's condition failed: someone else holds the name.
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return registries.ErrHostnameInUse
	}
	return nil
}

func (s *Store) HostnameChallenge(ctx context.Context, tenantID string) (string, error) {
	var token string
	read := func() error {
		return s.db.NewRaw("SELECT token FROM registry_hostname_challenges WHERE tenant_id = ?", tenantID).Scan(ctx, &token)
	}
	if err := read(); !errors.Is(err, sql.ErrNoRows) {
		return token, err
	}
	_, err := s.db.NewRaw("INSERT INTO registry_hostname_challenges (tenant_id, token) VALUES (?, ?) ON CONFLICT (tenant_id) DO NOTHING",
		tenantID, strings.ToLower(rand.Text())).Exec(ctx)
	if isPgError(err, "23503") {
		return "", registries.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return token, read()
}

func (s *Store) ListHostnames(ctx context.Context, tenantID, registryID string) ([]registries.RegistryHostname, error) {
	if _, err := s.GetAny(ctx, tenantID, registryID); err != nil {
		return nil, err
	}
	var rows []dbHostname
	err := s.db.NewSelect().Model(&rows).
		Where("registry_id = ? AND released_at IS NULL", registryID).
		OrderExpr("is_primary DESC, created_at ASC, hostname ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]registries.RegistryHostname, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) ListHostnamesFor(ctx context.Context, tenantID string, registryIDs []string) (map[string][]registries.RegistryHostname, error) {
	out := map[string][]registries.RegistryHostname{}
	if len(registryIDs) == 0 {
		return out, nil
	}
	var rows []dbHostname
	err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ? AND registry_id IN (?) AND released_at IS NULL", tenantID, bun.List(registryIDs)).
		OrderExpr("is_primary DESC, created_at ASC, hostname ASC").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.RegistryID] = append(out[r.RegistryID], r.toDomain())
	}
	return out, nil
}

// countCustom is what a registry's hostname limit applies to.
func countCustom(ctx context.Context, q bun.IDB, registryID string) (int, error) {
	return q.NewSelect().Model((*dbHostname)(nil)).
		Where("registry_id = ? AND kind = ? AND released_at IS NULL", registryID, string(registries.HostnameCustom)).
		Count(ctx)
}

func (s *Store) SetPrimaryHostname(ctx context.Context, tenantID, registryID, hostname string, limit int) (registries.Registry, error) {
	return s.setPrimary(ctx, tenantID, registryID, hostname, limit, true)
}

func (s *Store) SwitchPrimaryHostname(ctx context.Context, tenantID, registryID, hostname string) (registries.Registry, error) {
	return s.setPrimary(ctx, tenantID, registryID, hostname, 0, false)
}

// setPrimary makes hostname the primary. A host the registry does not hold is
// claimed when claim is set and is ErrHostnameNotHeld otherwise.
func (s *Store) setPrimary(ctx context.Context, tenantID, registryID, hostname string, limit int, claim bool) (registries.Registry, error) {
	var out registries.Registry
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", registryID, tenantID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		if registries.Addressing(row.Addressing) != registries.AddressingHostname {
			return fmt.Errorf("%w: only a hostname-addressed registry has a hostname", registries.ErrInvalid)
		}

		host := registries.NormalizeHostname(hostname)
		held := new(dbHostname)
		err = tx.NewSelect().Model(held).Where("hostname = ?", host).Scan(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		ours := err == nil && held.RegistryID == row.ID && held.ReleasedAt == nil
		if !ours {
			if !claim {
				return registries.ErrHostnameNotHeld
			}
			if host, err = registries.ValidateCustomHostname(host, s.base); err != nil {
				return err
			}
			if err := planlimit.Lock(ctx, tx, planlimit.RegistryHostnames, row.ID); err != nil {
				return err
			}
			claim := planlimit.Claim{Resource: planlimit.RegistryHostnames, Scope: row.ID, Limit: limit}
			if err := planlimit.Check(ctx, tx, claim, func(ctx context.Context, q bun.IDB) (int, error) {
				return countCustom(ctx, q, row.ID)
			}); err != nil {
				return err
			}
			if err := claimCustom(ctx, tx, row, host, s.base.Contains(host), s.verifies(host)); err != nil {
				return err
			}
		}

		if deref(row.Hostname) == host {
			out = row.toDomain()
			return nil
		}
		if _, err := tx.NewUpdate().Model((*dbHostname)(nil)).
			Set("is_primary = false").
			Where("registry_id = ? AND is_primary", row.ID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*dbHostname)(nil)).
			Set("is_primary = true").
			Where("hostname = ?", host).Exec(ctx); err != nil {
			return err
		}
		row.Hostname = &host
		row.UpdatedAt = time.Now()
		if _, err := tx.NewUpdate().Model(row).
			Column("hostname", "updated_at").WherePK().Returning("*").Exec(ctx); err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	if err != nil {
		return registries.Registry{}, err
	}
	return out, nil
}

func (s *Store) ReleaseHostname(ctx context.Context, tenantID, hostname string) (registries.Registry, error) {
	host := registries.NormalizeHostname(hostname)
	var out registries.Registry
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The registry row first, as SetPrimaryHostname does, so the two
		// cannot wait on each other.
		var registryID string
		err := tx.NewSelect().Model((*dbHostname)(nil)).Column("registry_id").
			Where("hostname = ? AND tenant_id = ? AND released_at IS NULL", host, tenantID).
			Scan(ctx, &registryID)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		row := new(dbRegistry)
		if err := tx.NewSelect().Model(row).Where("id = ?", registryID).For("UPDATE").Scan(ctx); err != nil {
			return err
		}

		held := new(dbHostname)
		err = tx.NewSelect().Model(held).
			Where("hostname = ? AND registry_id = ? AND released_at IS NULL", host, registryID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return registries.ErrNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case held.Kind == string(registries.HostnamePlatform):
			return registries.ErrHostnamePlatform
		case held.IsPrimary:
			return registries.ErrHostnamePrimary
		}

		if s.base.Contains(host) {
			// Reserved to the tenant: clients may still send it credentials.
			_, err = tx.NewUpdate().Model((*dbHostname)(nil)).
				Set("released_at = now()").Where("hostname = ?", host).Exec(ctx)
		} else {
			_, err = tx.NewDelete().Model((*dbHostname)(nil)).Where("hostname = ?", host).Exec(ctx)
		}
		if err != nil {
			return err
		}
		out = row.toDomain()
		return nil
	})
	if err != nil {
		return registries.Registry{}, err
	}
	return out, nil
}

func (s *Store) ListVerifiedHostnames(ctx context.Context, limit int) ([]registries.VerifiedHostname, error) {
	var rows []struct {
		Hostname           string     `bun:"hostname"`
		RegistryID         string     `bun:"registry_id"`
		TenantID           string     `bun:"tenant_id"`
		Platform           string     `bun:"platform"`
		VerifyFailingSince *time.Time `bun:"verify_failing_since"`
	}
	err := s.db.NewSelect().TableExpr("registry_hostnames AS h").
		ColumnExpr("h.hostname, h.registry_id, h.tenant_id, h.verify_failing_since").
		ColumnExpr("(SELECT p.hostname FROM registry_hostnames p WHERE p.registry_id = h.registry_id AND p.kind = 'platform') AS platform").
		Where("h.kind = 'custom' AND h.released_at IS NULL AND h.verified_at IS NOT NULL").
		OrderExpr("h.verified_at ASC, h.hostname ASC").
		Limit(limit).
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]registries.VerifiedHostname, len(rows))
	for i, r := range rows {
		out[i] = registries.VerifiedHostname{
			Hostname: r.Hostname, RegistryID: r.RegistryID, TenantID: r.TenantID,
			Platform: r.Platform, FailingSince: r.VerifyFailingSince,
		}
	}
	return out, nil
}

func (s *Store) RecordHostnameCheck(ctx context.Context, hostname string, passed bool, now time.Time, grace time.Duration) (registries.HostnameCheckResult, error) {
	host := registries.NormalizeHostname(hostname)
	var out registries.HostnameCheckResult
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The registry row first, as SetPrimaryHostname does.
		var registryID string
		err := tx.NewSelect().Model((*dbHostname)(nil)).Column("registry_id").
			Where("hostname = ? AND kind = 'custom' AND released_at IS NULL AND verified_at IS NOT NULL", host).
			Scan(ctx, &registryID)
		if errors.Is(err, sql.ErrNoRows) {
			out.Outcome = registries.HostnameCheckGone
			return nil
		}
		if err != nil {
			return err
		}
		row := new(dbRegistry)
		if err := tx.NewSelect().Model(row).Where("id = ?", registryID).For("UPDATE").Scan(ctx); err != nil {
			return err
		}
		held := new(dbHostname)
		err = tx.NewSelect().Model(held).
			Where("hostname = ? AND registry_id = ? AND released_at IS NULL AND verified_at IS NOT NULL", host, registryID).
			For("UPDATE").Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			out.Outcome = registries.HostnameCheckGone
			return nil
		}
		if err != nil {
			return err
		}
		out.Registry = row.toDomain()

		if passed {
			out.Outcome = registries.HostnameCheckPassed
			_, err = tx.NewUpdate().Model((*dbHostname)(nil)).
				Set("verified_at = ?", now).Set("verify_failing_since = NULL").
				Where("hostname = ?", host).Exec(ctx)
			return err
		}

		since := now
		if held.VerifyFailingSince != nil {
			since = *held.VerifyFailingSince
		} else {
			out.NewlyFailing = true
		}
		if now.Sub(since) < grace {
			out.Outcome = registries.HostnameCheckFailing
			_, err = tx.NewUpdate().Model((*dbHostname)(nil)).
				Set("verify_failing_since = ?", since).Where("hostname = ?", host).Exec(ctx)
			return err
		}

		// Out of grace: release the name. A primary falls back to the
		// registry's platform hostname, which cannot be released.
		out.Outcome, out.Primary = registries.HostnameCheckReleased, held.IsPrimary
		if held.IsPrimary {
			var platform string
			if err := tx.NewSelect().Model((*dbHostname)(nil)).Column("hostname").
				Where("registry_id = ? AND kind = 'platform'", registryID).Scan(ctx, &platform); err != nil {
				return err
			}
			if _, err := tx.NewUpdate().Model((*dbHostname)(nil)).
				Set("is_primary = false").Where("hostname = ?", host).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.NewUpdate().Model((*dbHostname)(nil)).
				Set("is_primary = true").Where("hostname = ?", platform).Exec(ctx); err != nil {
				return err
			}
			row.Hostname, row.UpdatedAt = &platform, now
			if _, err := tx.NewUpdate().Model(row).
				Column("hostname", "updated_at").WherePK().Returning("*").Exec(ctx); err != nil {
				return err
			}
			out.Registry = row.toDomain()
		}
		_, err = tx.NewDelete().Model((*dbHostname)(nil)).Where("hostname = ?", host).Exec(ctx)
		return err
	})
	if err != nil {
		return registries.HostnameCheckResult{}, err
	}
	return out, nil
}

var (
	_ registries.HostnameStore      = (*Store)(nil)
	_ registries.HostnameCheckStore = (*Store)(nil)
)
