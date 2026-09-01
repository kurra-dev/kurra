// Package usage records request/byte/hit-miss metering per
// tenant/project/ecosystem/day.
package usage

import "context"

// Recorder records one request's worth of usage. projectID may be empty
// for a tenant-wide request.
type Recorder interface {
	RecordRequest(ctx context.Context, tenantID, projectID, ecosystem string, bytes int64, hit bool) error
}

// Counters is a read-back of accumulated usage, returned by the admin API.
type Counters struct {
	Ecosystem     string `json:"ecosystem"`
	RequestCount  int64  `json:"request_count"`
	CacheHitCount int64  `json:"cache_hit_count"`
	BytesServed   int64  `json:"bytes_served"`
}

// Reader reads back accumulated usage for a tenant.
type Reader interface {
	TenantUsage(ctx context.Context, tenantID string) ([]Counters, error)
}

// Store combines Recorder and Reader.
type Store interface {
	Recorder
	Reader
}
