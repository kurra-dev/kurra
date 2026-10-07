// Package usage records request/byte/hit-miss metering per
// tenant/ecosystem/day.
package usage

import "context"

// Recorder records one request's worth of usage. bytes are bytes kurra
// streamed to the client.
type Recorder interface {
	RecordRequest(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error
}

// RedirectRecorder records a request kurra answered with a 307 to storage:
// bytes are the object's size, which the client downloads from storage, not
// from kurra. Optional, feature-detected on a Recorder.
type RedirectRecorder interface {
	RecordRedirect(ctx context.Context, tenantID, ecosystem string, bytes int64, hit bool) error
}

// Counters is a read-back of accumulated usage, returned by the admin API.
type Counters struct {
	Ecosystem     string `json:"ecosystem"`
	RequestCount  int64  `json:"request_count"`
	CacheHitCount int64  `json:"cache_hit_count"`
	// BytesServed are bytes kurra streamed to clients.
	BytesServed int64 `json:"bytes_served"`
	// BytesRedirected are bytes clients downloaded from the tenant's storage
	// after kurra redirected them there.
	BytesRedirected int64 `json:"bytes_redirected"`
} //@name UsageCounters

// Reader reads back accumulated usage for a tenant.
type Reader interface {
	TenantUsage(ctx context.Context, tenantID string) ([]Counters, error)
}

// Store combines Recorder and Reader.
type Store interface {
	Recorder
	Reader
}
