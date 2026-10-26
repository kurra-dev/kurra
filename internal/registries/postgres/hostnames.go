package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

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
		Hostname:   h.Hostname,
		Kind:       registries.HostnameKind(h.Kind),
		Primary:    h.IsPrimary,
		CreatedAt:  h.CreatedAt,
		VerifiedAt: h.VerifiedAt,
	}
}

// hostnameWhere finds the registry a host belongs to, whichever of its hosts
// it is. A released host no longer serves.
const hostnameWhere = "id IN (SELECT registry_id FROM registry_hostnames WHERE hostname = ? AND released_at IS NULL)"

// insertHostnames writes the hosts of a registry just inserted. A clash on
// the platform host means the slug is taken (another registry's custom host
// can hold the name); a clash on the custom host means that host is.
func insertHostnames(ctx context.Context, idb bun.IDB, row *dbRegistry, hosts hostPlan) error {
	if hosts.none() {
		return nil
	}
	add := func(host string, kind registries.HostnameKind, primary bool, clash error) error {
		h := &dbHostname{
			Hostname: host, RegistryID: row.ID, TenantID: row.TenantID,
			Kind: string(kind), IsPrimary: primary,
		}
		if _, err := idb.NewInsert().Model(h).Exec(ctx); err != nil {
			if isPgError(err, "23505") {
				return clash
			}
			return err
		}
		return nil
	}
	if err := add(hosts.platform, registries.HostnamePlatform, hosts.custom == "", registries.ErrConflict); err != nil {
		return err
	}
	if hosts.custom == "" {
		return nil
	}
	return add(hosts.custom, registries.HostnameCustom, true, registries.ErrHostnameInUse)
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

func (s *Store) SetPrimaryHostname(ctx context.Context, tenantID, registryID, hostname string) (registries.Registry, error) {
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
		err = tx.NewSelect().Model(held).Where("hostname = ?", host).For("UPDATE").Scan(ctx)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if host, err = registries.ValidateCustomHostname(host, s.base); err != nil {
				return err
			}
			add := &dbHostname{
				Hostname: host, RegistryID: row.ID, TenantID: row.TenantID,
				Kind: string(registries.HostnameCustom),
			}
			if _, err := tx.NewInsert().Model(add).Exec(ctx); err != nil {
				if isPgError(err, "23505") {
					return registries.ErrHostnameInUse
				}
				return err
			}
		case err != nil:
			return err
		case held.RegistryID != row.ID || held.ReleasedAt != nil:
			return registries.ErrHostnameInUse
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

var _ registries.HostnameStore = (*Store)(nil)
