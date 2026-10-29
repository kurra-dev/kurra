// Package postgres is the PostgreSQL implementation of usage.Recorder,
// usage.BatchRecorder and usage.Reader, built on bun
// (github.com/uptrace/bun).
package postgres

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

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

// batchUpsert adds a batch of counts to their days' rows. Periods of one day
// are summed first, since one statement cannot update a row twice; the rows
// are written in key order, so two replicas flushing at once cannot deadlock.
// Counts of a tenant deleted since they were recorded are dropped.
const batchUpsert = `
INSERT INTO usage_daily_counters AS u
	(tenant_id, ecosystem, day, request_count, cache_hit_count, bytes_served, bytes_redirected)
SELECT v.tenant_id, v.ecosystem, v.at::date, sum(v.requests), sum(v.hits), sum(v.served), sum(v.redirected)
FROM unnest(?::uuid[], ?::text[], ?::timestamptz[], ?::bigint[], ?::bigint[], ?::bigint[], ?::bigint[])
	AS v(tenant_id, ecosystem, at, requests, hits, served, redirected)
JOIN tenants t ON t.id = v.tenant_id
GROUP BY v.tenant_id, v.ecosystem, v.at::date
ORDER BY v.tenant_id, v.ecosystem, v.at::date
ON CONFLICT (tenant_id, ecosystem, day) DO UPDATE SET
	request_count = u.request_count + EXCLUDED.request_count,
	cache_hit_count = u.cache_hit_count + EXCLUDED.cache_hit_count,
	bytes_served = u.bytes_served + EXCLUDED.bytes_served,
	bytes_redirected = u.bytes_redirected + EXCLUDED.bytes_redirected`

// RecordBatch implements usage.BatchRecorder. The day of each count is its
// At in the database session's time zone, the same day current_date gives.
// A count whose tenant id is not a UUID is dropped: no row could hold it, and
// it must not fail the batch it is in.
func (s *Store) RecordBatch(ctx context.Context, batch []usage.Count) error {
	n := len(batch)
	tenants, ecosystems := make([]string, 0, n), make([]string, 0, n)
	at := make([]time.Time, 0, n)
	requests, hits, served, redirected := make([]int64, 0, n), make([]int64, 0, n), make([]int64, 0, n), make([]int64, 0, n)
	for _, c := range batch {
		id, err := uuid.Parse(c.TenantID)
		if err != nil {
			slog.WarnContext(ctx, "usage dropped: tenant id is not a UUID", "tenant_id", c.TenantID, "requests", c.Requests)
			continue
		}
		tenants = append(tenants, id.String())
		ecosystems = append(ecosystems, c.Ecosystem)
		at = append(at, c.At)
		requests = append(requests, c.Requests)
		hits = append(hits, c.CacheHits)
		served = append(served, c.BytesServed)
		redirected = append(redirected, c.BytesRedirected)
	}
	if len(tenants) == 0 {
		return nil
	}
	_, err := s.db.NewRaw(batchUpsert,
		pgdialect.Array(tenants), pgdialect.Array(ecosystems), pgdialect.Array(at),
		pgdialect.Array(requests), pgdialect.Array(hits), pgdialect.Array(served), pgdialect.Array(redirected),
	).Exec(ctx)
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
	_ usage.BatchStore       = (*Store)(nil)
)
