// Package usage records the metering plumbing called out in
// the product scope doc's Phase 1 plan: request count, bytes served, and cache
// hit/miss per tenant/project/ecosystem/day. It exists ahead of any pricing
// decision — the instrumentation shouldn't wait on the billing model.
package usage

import "context"

// Recorder records one request's worth of usage. projectID may be empty
// for a tenant-wide request.
type Recorder interface {
	RecordRequest(ctx context.Context, tenantID, projectID, ecosystem string, bytes int64, hit bool) error
}

// Counters is a read-back of accumulated usage, returned by the admin API.
type Counters struct {
	Ecosystem     string
	RequestCount  int64
	CacheHitCount int64
	BytesServed   int64
}

// Reader reads back accumulated usage for a tenant.
type Reader interface {
	TenantUsage(ctx context.Context, tenantID string) ([]Counters, error)
}

// Store combines Recorder and Reader — the full interface the postgres
// implementation satisfies, and what internal/api.Deps depends on.
type Store interface {
	Recorder
	Reader
}
