// Package postgres is the PostgreSQL implementation of usage.Recorder and
// usage.Reader, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/usage"
)

// Store implements usage.Recorder and usage.Reader against a *bun.DB opened
// with internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return s.record(ctx, tenantID, ecosystem, bytes, 0, hit)
}

// RecordRedirect implements usage.RedirectRecorder.
func (s *Store) RecordRedirect(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	return s.record(ctx, tenantID, ecosystem, 0, bytes, hit)
}

func (s *Store) record(ctx context.Context, tenantID, ecosystem string, served, redirected int64, hit bool) error {
	var hitDelta int64
	if hit {
		hitDelta = 1
	}

	row := &usageDailyCounter{
		TenantID:        tenantID,
		Ecosystem:       ecosystem,
		RequestCount:    1,
		CacheHitCount:   hitDelta,
		BytesServed:     served,
		BytesRedirected: redirected,
	}

	// "u" is the model's bun alias (bun aliases the INSERT target), not
	// the literal table name — Postgres rejects the latter once a query
	// aliases it.
	_, err := s.db.NewInsert().
		Model(row).
		Value("day", "current_date").
		On("CONFLICT (tenant_id, ecosystem, day) DO UPDATE").
		Set("request_count = u.request_count + 1").
		Set("cache_hit_count = u.cache_hit_count + EXCLUDED.cache_hit_count").
		Set("bytes_served = u.bytes_served + EXCLUDED.bytes_served").
		Set("bytes_redirected = u.bytes_redirected + EXCLUDED.bytes_redirected").
		Exec(ctx)
	return err
}

func (s *Store) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	var rows []usageAggregate
	err := s.db.NewSelect().
		Model((*usageDailyCounter)(nil)).
		ColumnExpr("ecosystem").
		ColumnExpr("sum(request_count) AS request_count").
		ColumnExpr("sum(cache_hit_count) AS cache_hit_count").
		ColumnExpr("sum(bytes_served) AS bytes_served").
		ColumnExpr("sum(bytes_redirected) AS bytes_redirected").
		Where("tenant_id = ?", tenantID).
		GroupExpr("ecosystem").
		OrderExpr("ecosystem").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}

	out := make([]usage.Counters, len(rows))
	for i, r := range rows {
		out[i] = usage.Counters{
			Ecosystem:       r.Ecosystem,
			RequestCount:    r.RequestCount,
			CacheHitCount:   r.CacheHitCount,
			BytesServed:     r.BytesServed,
			BytesRedirected: r.BytesRedirected,
		}
	}
	return out, nil
}

var (
	_ usage.Recorder         = (*Store)(nil)
	_ usage.RedirectRecorder = (*Store)(nil)
	_ usage.Reader           = (*Store)(nil)
)
