package transfer

import (
	"context"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

// BenchmarkMetrics_Transfer is what one streamed response costs the transfer
// metrics with a real SDK provider: counted active, then its outcome recorded.
func BenchmarkMetrics_Transfer(b *testing.B) {
	m := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewManualReader())))
	ctx := context.Background()
	l := Labels{Ecosystem: "npm", Cache: "hit"}
	o := Outcome{Terminator: None, Phase: Last, Sent: 64 << 10, Duration: 3 * time.Millisecond, TTFB: time.Millisecond}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			m.Started(ctx, l)
			m.Stopped(ctx, l)
			m.Record(ctx, l, o)
		}
	})
}
