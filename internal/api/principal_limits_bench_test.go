package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// BenchmarkTenantRateLimit_Admitted is the inbound limits' cost to a request
// they admit, as every cache hit is: one tenant's requests through
// TenantRateLimit to a handler that answers at once, with limits that never
// bind. limits=tenant is the tenant-only path, limits=principal the shared one.
func BenchmarkTenantRateLimit_Admitted(b *testing.B) {
	for _, mode := range []string{"tenant", "principal"} {
		for _, principals := range []int{1, 64} {
			for _, parallel := range []bool{false, true} {
				name := "limits=" + mode + "/principals=" + strconv.Itoa(principals) + "/parallel=" + strconv.FormatBool(parallel)
				b.Run(name, func(b *testing.B) {
					deps := Deps{
						RateLimitTokens:             ratelimit.NewTokenBucket(),
						RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
						RateLimitDefaultRPS:         1e9,
						RateLimitDefaultBurst:       1 << 30,
						RateLimitDefaultConcurrency: 1 << 20,
					}
					if mode == "principal" {
						deps.RateLimitPrincipals = NewPrincipalLimits()
					}
					byToken := map[string]auth.Principal{}
					tokens := make([]string, principals)
					for i := range tokens {
						tokens[i] = "user-" + strconv.Itoa(i)
						byToken[tokens[i]] = auth.Principal{TenantID: "t1", UserID: tokens[i]}
					}
					engine := newPrincipalTestRouter(deps, byToken, nil)
					var next atomic.Int64
					serve := func(token string) {
						req := httptest.NewRequest(http.MethodGet, "/test", nil)
						req.Header.Set("Authorization", token)
						rec := httptest.NewRecorder()
						engine.ServeHTTP(rec, req)
						if rec.Code != http.StatusOK {
							b.Fatalf("status %d", rec.Code)
						}
					}
					b.ReportAllocs()
					b.ResetTimer()
					if !parallel {
						for i := 0; b.Loop(); i++ {
							serve(tokens[i%principals])
						}
						return
					}
					b.RunParallel(func(pb *testing.PB) {
						token := tokens[int(next.Add(1))%principals]
						for pb.Next() {
							serve(token)
						}
					})
				})
			}
		}
	}
}
