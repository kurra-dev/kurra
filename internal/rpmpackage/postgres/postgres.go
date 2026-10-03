// Package postgres is the PostgreSQL implementation of
// rpmpackage.Store, built on bun (github.com/uptrace/bun). One flat
// table (no package/version split — see rpmpackage's own package doc
// and the rpm_packages migration's comment on why).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:rpm_packages,alias:p"`

	ID            string                  `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string                  `bun:"tenant_id,notnull"`
	UpstreamID    string                  `bun:"upstream_id,notnull"`
	Name          string                  `bun:"name,notnull"`
	Epoch         int                     `bun:"epoch,notnull"`
	Version       string                  `bun:"version,notnull"`
	Release       string                  `bun:"release,notnull"`
	Arch          string                  `bun:"arch,notnull"`
	Summary       string                  `bun:"summary,notnull"`
	Description   string                  `bun:"description,notnull"`
	License       string                  `bun:"license,notnull"`
	BuildTime     time.Time               `bun:"build_time"`
	SizeInstalled int64                   `bun:"size_installed,notnull"`
	Provides      []rpmpackage.Dependency `bun:"provides,type:jsonb,notnull"`
	Requires      []rpmpackage.Dependency `bun:"requires,type:jsonb,notnull"`
	ContentDigest string                  `bun:"content_digest,notnull"`
	SizeBytes     int64                   `bun:"size_bytes,notnull"`
	CreatedAt     time.Time               `bun:"created_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() rpmpackage.Package {
	return rpmpackage.Package{
		ID:            p.ID,
		TenantID:      p.TenantID,
		UpstreamID:    p.UpstreamID,
		Name:          p.Name,
		Epoch:         p.Epoch,
		Version:       p.Version,
		Release:       p.Release,
		Arch:          p.Arch,
		Summary:       p.Summary,
		Description:   p.Description,
		License:       p.License,
		BuildTime:     p.BuildTime,
		SizeInstalled: p.SizeInstalled,
		Provides:      p.Provides,
		Requires:      p.Requires,
		ContentDigest: p.ContentDigest,
		SizeBytes:     p.SizeBytes,
		CreatedAt:     p.CreatedAt,
	}
}

// Store implements rpmpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) ListPackages(ctx context.Context, tenantID, upstreamID string) ([]rpmpackage.Package, error) {
	var rows []dbPackage
	if err := s.db.NewSelect().Model(&rows).
		Where("tenant_id = ?", tenantID).
		Where("upstream_id = ?", upstreamID).
		Order("created_at").
		Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rpmpackage.Package, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetPackage(ctx context.Context, tenantID, upstreamID, name, version, release, arch string) (rpmpackage.Package, error) {
	var row dbPackage
	err := s.db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("upstream_id = ?", upstreamID).
		Where("name = ?", name).
		Where("version = ?", version).
		Where("release = ?", release).
		Where("arch = ?", arch).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return rpmpackage.Package{}, rpmpackage.ErrNotFound
	}
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// PutPackage inserts p, then runs store before commit — see
// rpmpackage.Store. The unique constraint includes epoch but the blob key
// doesn't, so a transaction-scoped advisory lock on the epoch-less
// name+version+release+arch serializes uploads that would share a key,
// and the existence check under it is what returns ErrPackageExists.
func (s *Store) PutPackage(ctx context.Context, tenantID, upstreamID string, p rpmpackage.Package, store func(ctx context.Context) error) (rpmpackage.Package, error) {
	row := &dbPackage{
		TenantID:      tenantID,
		UpstreamID:    upstreamID,
		Name:          p.Name,
		Epoch:         p.Epoch,
		Version:       p.Version,
		Release:       p.Release,
		Arch:          p.Arch,
		Summary:       p.Summary,
		Description:   p.Description,
		License:       p.License,
		BuildTime:     p.BuildTime,
		SizeInstalled: p.SizeInstalled,
		Provides:      p.Provides,
		Requires:      p.Requires,
		ContentDigest: p.ContentDigest,
		SizeBytes:     p.SizeBytes,
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		lockKey := fmt.Sprintf("rpm_packages/%s/%s-%s-%s.%s", upstreamID, p.Name, p.Version, p.Release, p.Arch)
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", lockKey); err != nil {
			return err
		}
		exists, err := tx.NewSelect().Model((*dbPackage)(nil)).
			Where("upstream_id = ?", upstreamID).
			Where("name = ?", p.Name).
			Where("version = ?", p.Version).
			Where("release = ?", p.Release).
			Where("arch = ?", p.Arch).
			Exists(ctx)
		if err != nil {
			return err
		}
		if exists {
			return rpmpackage.ErrPackageExists
		}
		if _, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return rpmpackage.ErrPackageExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return rpmpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ rpmpackage.Store = (*Store)(nil)
