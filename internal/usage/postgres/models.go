package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// usageDailyCounter is the usage_daily_counters row model for writes.
type usageDailyCounter struct {
	bun.BaseModel `bun:"table:usage_daily_counters,alias:u"`

	ID            int64     `bun:"id,pk,autoincrement"`
	TenantID      string    `bun:"tenant_id,notnull"`
	Ecosystem     string    `bun:"ecosystem,notnull"`
	Day           time.Time `bun:"day,notnull"`
	RequestCount  int64     `bun:"request_count,notnull,default:0"`
	CacheHitCount int64     `bun:"cache_hit_count,notnull,default:0"`
	BytesServed   int64     `bun:"bytes_served,notnull,default:0"`
	// BytesRedirected are bytes clients fetched from storage after a 307.
	BytesRedirected int64 `bun:"bytes_redirected,notnull,default:0"`
}

// usageAggregate is the shape of the per-ecosystem SUM(...) GROUP BY read,
// which has no table of its own.
type usageAggregate struct {
	Ecosystem       string `bun:"ecosystem"`
	RequestCount    int64  `bun:"request_count"`
	CacheHitCount   int64  `bun:"cache_hit_count"`
	BytesServed     int64  `bun:"bytes_served"`
	BytesRedirected int64  `bun:"bytes_redirected"`
}
