// Package pendingreapertest records what a pending-claim reaper run is
// observable by: its log lines, its counter and its audit events. Tests of the
// shared job and of each ecosystem's wiring use it to pin that output as
// strings.
package pendingreapertest

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/audit"
)

// Log is one log line: the level, the message and its attributes as
// "key=value" strings in call order.
type Log struct {
	Level string   `json:"level"`
	Msg   string   `json:"msg"`
	Attrs []string `json:"attrs"`
}

// Counter is the one instrument a run created: the meter (scope) it came
// from, its name and description, and its value by "result" attribute.
type Counter struct {
	Meter       string           `json:"meter"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	ByResult    map[string]int64 `json:"by_result"`
}

// Event is an audit event reduced to the fields a reaper sets.
type Event struct {
	Actor    string         `json:"actor"`
	Action   string         `json:"action"`
	TenantID string         `json:"tenant_id"`
	Metadata map[string]any `json:"metadata"`
}

// Observer collects the output of runs. Create it with New.
type Observer struct {
	// Provider is the meter provider to hand to the job's WithMetrics.
	Provider *metric.MeterProvider

	mu     sync.Mutex
	reader *metric.ManualReader
	logs   []Log
	events []Event
	// AuditErr, when set, is returned by Record after the event is recorded.
	AuditErr error
}

// New returns an Observer and routes the default slog logger to it until the
// test ends. Tests that use it must not run in parallel.
func New(t testing.TB) *Observer {
	t.Helper()
	reader := metric.NewManualReader()
	o := &Observer{reader: reader, Provider: metric.NewMeterProvider(metric.WithReader(reader))}
	prev := slog.Default()
	slog.SetDefault(slog.New(&handler{o: o}))
	t.Cleanup(func() {
		slog.SetDefault(prev)
		_ = o.Provider.Shutdown(context.Background())
	})
	return o
}

// Record implements the job's Auditor.
func (o *Observer) Record(_ context.Context, e audit.Event) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, Event{Actor: e.Actor, Action: e.Action, TenantID: e.TenantID, Metadata: maps.Clone(e.Metadata)})
	return o.AuditErr
}

// Logs returns the lines logged so far.
func (o *Observer) Logs() []Log {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.logs)
}

// Events returns the audit events recorded so far.
func (o *Observer) Events() []Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.events)
}

// Counter returns the counter the job created, or false when none has a point.
func (o *Observer) Counter(t testing.TB) (Counter, bool) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := o.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	for _, sm := range rm.ScopeMetrics {
		if len(sm.Metrics) == 0 {
			continue
		}
		m := sm.Metrics[0]
		sum, ok := m.Data.(metricdata.Sum[int64])
		if !ok {
			t.Fatalf("metric %s is %T, want an int64 sum", m.Name, m.Data)
		}
		c := Counter{Meter: sm.Scope.Name, Name: m.Name, Description: m.Description, ByResult: map[string]int64{}}
		for _, dp := range sum.DataPoints {
			v, _ := dp.Attributes.Value("result")
			c.ByResult[v.AsString()] += dp.Value
		}
		return c, true
	}
	return Counter{}, false
}

type handler struct{ o *Observer }

func (h *handler) Enabled(context.Context, slog.Level) bool { return true }

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	l := Log{Level: r.Level.String(), Msg: r.Message, Attrs: []string{}}
	r.Attrs(func(a slog.Attr) bool {
		l.Attrs = append(l.Attrs, fmt.Sprintf("%s=%s", a.Key, a.Value.String()))
		return true
	})
	h.o.mu.Lock()
	defer h.o.mu.Unlock()
	h.o.logs = append(h.o.logs, l)
	return nil
}

func (h *handler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *handler) WithGroup(string) slog.Handler      { return h }
