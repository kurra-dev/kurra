package transfer

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

// Labels are what a transfer's metrics are broken down by besides how it
// ended; never an artifact name.
type Labels struct {
	// Tenant is the requesting tenant's id; "" for a request with none.
	Tenant string
	// Ecosystem is a known ecosystem's wire name, or "other".
	Ecosystem string
	// Cache is "hit", "miss", "hosted" or "none".
	Cache string
}

// Outcome is how one transfer ended.
type Outcome struct {
	Terminator Terminator
	Phase      Phase
	// Sent is the body bytes written to the client.
	Sent int64
	// Duration runs from the start of the request to the end of the body.
	Duration time.Duration
	// TTFB runs from the start of the request to the first body byte;
	// negative when none was sent.
	TTFB time.Duration
}

// Metrics records transfers: how many are streaming now, and the bytes,
// duration and time to first byte of each, by how it ended.
type Metrics struct {
	active   metric.Int64UpDownCounter
	bytes    metric.Int64Counter
	duration metric.Float64Histogram
	ttfb     metric.Float64Histogram
	// off is set when metrics are disabled, so nothing is built to record.
	off bool

	mu   sync.RWMutex
	sets map[setKey]setOpts
}

var (
	durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800}
	ttfbBuckets     = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
)

// NewMetrics registers the transfer instruments with mp; nil, or a no-op
// provider, records nothing.
func NewMetrics(mp metric.MeterProvider) *Metrics {
	m := &Metrics{sets: map[setKey]setOpts{}}
	if _, isNoop := mp.(noop.MeterProvider); mp == nil || isNoop {
		m.off = true
		mp = noop.NewMeterProvider()
	}
	meter := mp.Meter("kurra/transfer")
	fallback := noop.NewMeterProvider().Meter("kurra/transfer")
	var err error
	if m.active, err = meter.Int64UpDownCounter("transfer.active",
		metric.WithDescription("Response bodies being sent now, by tenant, ecosystem and cache status"),
		metric.WithUnit("{transfer}"),
	); err != nil {
		m.active, _ = fallback.Int64UpDownCounter("transfer.active")
	}
	if m.bytes, err = meter.Int64Counter("transfer.sent",
		metric.WithDescription("Response body bytes sent, by tenant, ecosystem, cache status, terminator and phase"),
		metric.WithUnit("By"),
	); err != nil {
		m.bytes, _ = fallback.Int64Counter("transfer.sent")
	}
	if m.duration, err = meter.Float64Histogram("transfer.duration",
		metric.WithDescription("Time from the request to the end of its response body, by tenant, ecosystem, cache status, terminator and phase"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationBuckets...),
	); err != nil {
		m.duration, _ = fallback.Float64Histogram("transfer.duration")
	}
	if m.ttfb, err = meter.Float64Histogram("transfer.ttfb",
		metric.WithDescription("Time from the request to the first byte of its response body, by tenant, ecosystem and cache status"),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(ttfbBuckets...),
	); err != nil {
		m.ttfb, _ = fallback.Float64Histogram("transfer.ttfb")
	}
	return m
}

// setKey names one attribute set: the labels alone, or with an outcome.
type setKey struct {
	Labels
	term  Terminator
	phase Phase
}

// setOpts are one attribute set as the options an instrument takes, built once:
// the cache grows with the tenants, and with small fixed sets otherwise, and a
// transfer allocates nothing to record.
type setOpts struct {
	add []metric.AddOption
	rec []metric.RecordOption
}

func (m *Metrics) opts(k setKey) setOpts {
	m.mu.RLock()
	o, ok := m.sets[k]
	m.mu.RUnlock()
	if ok {
		return o
	}
	kv := []attribute.KeyValue{attribute.String("tenant_id", k.Tenant), attribute.String("ecosystem", k.Ecosystem), attribute.String("cache_status", k.Cache)}
	if k.term != "" {
		kv = append(kv, attribute.String("terminator", string(k.term)), attribute.String("phase", string(k.phase)))
	}
	set := metric.WithAttributeSet(attribute.NewSet(kv...))
	o = setOpts{add: []metric.AddOption{set}, rec: []metric.RecordOption{set}}
	m.mu.Lock()
	m.sets[k] = o
	m.mu.Unlock()
	return o
}

// Started counts a transfer that began sending its body.
func (m *Metrics) Started(ctx context.Context, l Labels) {
	if m.off {
		return
	}
	m.active.Add(ctx, 1, m.opts(setKey{Labels: l}).add...)
}

// Stopped uncounts a transfer Started counted.
func (m *Metrics) Stopped(ctx context.Context, l Labels) {
	if m.off {
		return
	}
	m.active.Add(ctx, -1, m.opts(setKey{Labels: l}).add...)
}

// Record records how a transfer ended.
func (m *Metrics) Record(ctx context.Context, l Labels, o Outcome) {
	if m.off {
		return
	}
	if o.TTFB >= 0 {
		m.ttfb.Record(ctx, o.TTFB.Seconds(), m.opts(setKey{Labels: l}).rec...)
	}
	set := m.opts(setKey{Labels: l, term: o.Terminator, phase: o.Phase})
	m.bytes.Add(ctx, o.Sent, set.add...)
	m.duration.Record(ctx, o.Duration.Seconds(), set.rec...)
}
