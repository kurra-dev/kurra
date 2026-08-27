// Package postgres is the PostgreSQL implementation of usage.Recorder and
// usage.Reader.
package postgres

import (
	"context"
	"database/sql"

	"github.com/therealgambo/cachegate/internal/usage"
)

// Store implements usage.Recorder and usage.Reader against a *sql.DB opened
// with internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *sql.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *sql.DB) *Store {
	return &Store{db: database}
}

func (s *Store) RecordRequest(ctx context.Context, tenantID, projectID, ecosystem string, bytes int64, hit bool) error {
	var projectArg any
	if projectID != "" {
		projectArg = projectID
	}

	hitDelta := 0
	if hit {
		hitDelta = 1
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO usage_daily_counters (tenant_id, project_id, ecosystem, day, request_count, cache_hit_count, bytes_served)
		VALUES ($1, $2, $3, current_date, 1, $4, $5)
		ON CONFLICT (tenant_id, COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid), ecosystem, day)
		DO UPDATE SET
			request_count = usage_daily_counters.request_count + 1,
			cache_hit_count = usage_daily_counters.cache_hit_count + EXCLUDED.cache_hit_count,
			bytes_served = usage_daily_counters.bytes_served + EXCLUDED.bytes_served
	`, tenantID, projectArg, ecosystem, hitDelta, bytes)
	return err
}

func (s *Store) TenantUsage(ctx context.Context, tenantID string) ([]usage.Counters, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ecosystem, sum(request_count), sum(cache_hit_count), sum(bytes_served)
		FROM usage_daily_counters
		WHERE tenant_id = $1
		GROUP BY ecosystem
		ORDER BY ecosystem
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []usage.Counters
	for rows.Next() {
		var c usage.Counters
		if err := rows.Scan(&c.Ecosystem, &c.RequestCount, &c.CacheHitCount, &c.BytesServed); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

var (
	_ usage.Recorder = (*Store)(nil)
	_ usage.Reader   = (*Store)(nil)
)
