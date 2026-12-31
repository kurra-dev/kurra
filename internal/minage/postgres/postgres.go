// Package postgres is the PostgreSQL implementation of minage.Store.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/minage"
)

// putBatch bounds one INSERT: a large package can have thousands of
// versions.
const putBatch = 1000

// row is what PutMany inserts. first_seen_at is left to the column default
// (the database clock), so a replica with a slow clock cannot under-hold.
type row struct {
	bun.BaseModel `bun:"table:minage_release_times,alias:m"`

	TenantID   string    `bun:"tenant_id,pk,type:uuid"`
	RegistryID string    `bun:"registry_id,pk"`
	Ecosystem  string    `bun:"ecosystem,pk"`
	Name       string    `bun:"name,pk"`
	Version    string    `bun:"version,pk"`
	ReleasedAt time.Time `bun:"released_at,notnull"`
}

// readRow is what Get selects.
type readRow struct {
	bun.BaseModel `bun:"table:minage_release_times,alias:m"`

	ReleasedAt  time.Time `bun:"released_at"`
	FirstSeenAt time.Time `bun:"first_seen_at"`
}

// Store implements minage.Store.
type Store struct{ db *bun.DB }

// New returns a Store over db.
func New(db *bun.DB) *Store { return &Store{db: db} }

var _ minage.Store = (*Store)(nil)

func (s *Store) Get(ctx context.Context, k minage.Key) (minage.Entry, bool, error) {
	var r readRow
	err := s.db.NewSelect().Model(&r).
		ColumnExpr("m.released_at").
		ColumnExpr("COALESCE(m.first_seen_at, m.observed_at) AS first_seen_at").
		Where("m.tenant_id = ?", k.TenantID).
		Where("m.registry_id = ?", k.RegistryID).
		Where("m.ecosystem = ?", k.Ecosystem).
		Where("m.name = ?", k.Name).
		Where("m.version = ?", k.Version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return minage.Entry{}, false, nil
	}
	if err != nil {
		return minage.Entry{}, false, err
	}
	return minage.Entry{ReleasedAt: r.ReleasedAt, FirstSeen: r.FirstSeenAt}, true, nil
}

// PutMany inserts in version order, so two replicas upserting overlapping
// sets take row locks in the same order. A conflict rewrites the upstream's
// statement and leaves first_seen_at alone: the earliest insert wins.
func (s *Store) PutMany(ctx context.Context, k minage.Key, times map[string]time.Time) error {
	versions := make([]string, 0, len(times))
	for v := range times {
		versions = append(versions, v)
	}
	slices.Sort(versions)

	rows := make([]row, 0, min(len(versions), putBatch))
	flush := func() error {
		if len(rows) == 0 {
			return nil
		}
		_, err := s.db.NewInsert().Model(&rows).
			On("CONFLICT (tenant_id, registry_id, ecosystem, name, version) DO UPDATE").
			Set("released_at = EXCLUDED.released_at").
			Set("observed_at = now()").
			Set("first_seen_at = COALESCE(m.first_seen_at, m.observed_at)").
			Exec(ctx)
		rows = rows[:0]
		return err
	}
	for _, version := range versions {
		rows = append(rows, row{TenantID: k.TenantID, RegistryID: k.RegistryID, Ecosystem: k.Ecosystem, Name: k.Name, Version: version, ReleasedAt: times[version]})
		if len(rows) == putBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

func (s *Store) LowerFirstSeen(ctx context.Context, k minage.Key, at time.Time) error {
	_, err := s.db.NewUpdate().Model((*row)(nil)).
		Set("first_seen_at = ?", at).
		Where("m.tenant_id = ?", k.TenantID).
		Where("m.registry_id = ?", k.RegistryID).
		Where("m.ecosystem = ?", k.Ecosystem).
		Where("m.name = ?", k.Name).
		Where("m.version = ?", k.Version).
		Where("COALESCE(m.first_seen_at, m.observed_at) > ?", at).
		Exec(ctx)
	return err
}

func (s *Store) Forget(ctx context.Context, tenantID, registryID string) error {
	_, err := s.db.NewDelete().Model((*row)(nil)).
		Where("m.tenant_id = ?", tenantID).
		Where("m.registry_id = ?", registryID).
		Exec(ctx)
	return err
}
