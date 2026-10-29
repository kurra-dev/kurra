package tenancy

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/org"
)

// slowTenants answers GetTenant after delay, like a database round trip, and
// counts the reads.
type slowTenants struct {
	Store
	delay time.Duration
	reads *loadtest.Counter
}

func (s slowTenants) GetTenant(_ context.Context, id string) (Tenant, error) {
	s.reads.Add(1)
	time.Sleep(s.delay)
	return Tenant{ID: id, OrganizationID: "o1", Settings: map[string]any{"advisory_block_enabled": true}}, nil
}

type staticOrgs struct{ org.Store }

func (staticOrgs) GetOrganization(context.Context, string) (org.Organization, error) {
	return org.Organization{ID: "o1"}, nil
}

// BenchmarkSettingsCacheExpiry reads one tenant's settings from many clients
// while the TTL keeps running out. ttl=5ms is a stress shape, expiring every
// few reads' worth of time; ttl=250ms keeps the ratio of TTL to read time
// closer to production's.
func BenchmarkSettingsCacheExpiry(b *testing.B) {
	b.Cleanup(func() { SetSettingsCacheTTL(0) })
	for _, ttl := range []time.Duration{5 * time.Millisecond, 250 * time.Millisecond} {
		for _, workers := range []int{1, 16, 64, 256} {
			b.Run(fmt.Sprintf("ttl=%s/workers=%d", ttl, workers), func(b *testing.B) {
				SetSettingsCacheTTL(ttl)
				reads := &loadtest.Counter{}
				c := NewCachedEffectiveSettings(slowTenants{delay: time.Millisecond, reads: reads}, staticOrgs{})
				loadtest.Run(b, workers, func(ctx context.Context) error {
					_, err := c.EffectiveSettings(ctx, "t1")
					return err
				})
				reads.ReportPerOp(b, "store-calls/op")
			})
		}
	}
}
