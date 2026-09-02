package observability

import (
	"context"
	"testing"
	"time"
)

func TestSetup_Disabled(t *testing.T) {
	providers, shutdown, err := Setup(context.Background(), Config{
		ServiceName:    "kurra-test",
		ServiceVersion: "test",
		Environment:    "test",
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if providers.TracerProvider == nil {
		t.Fatal("TracerProvider is nil")
	}
	if providers.MeterProvider == nil {
		t.Fatal("MeterProvider is nil")
	}
	if providers.MetricsHandler != nil {
		t.Fatal("expected a nil MetricsHandler when MetricsEnabled is false")
	}

	// A real span/instrument on the no-op providers must be safe and
	// cheap to use unconditionally — this is the whole point of the
	// no-op-when-disabled design (see the architecture doc).
	_, span := providers.TracerProvider.Tracer("test").Start(context.Background(), "test-span")
	span.End()
	counter, err := providers.MeterProvider.Meter("test").Int64Counter("test.counter")
	if err != nil {
		t.Fatalf("Int64Counter: %v", err)
	}
	counter.Add(context.Background(), 1)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	// Safe to call more than once.
	if err := shutdown(ctx); err != nil {
		t.Fatalf("second shutdown: %v", err)
	}
}

func TestSetup_MetricsEnabled(t *testing.T) {
	providers, shutdown, err := Setup(context.Background(), Config{
		ServiceName:    "kurra-test",
		ServiceVersion: "test",
		Environment:    "test",
		MetricsEnabled: true,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(ctx)
	}()

	if providers.MetricsHandler == nil {
		t.Fatal("expected a non-nil MetricsHandler when MetricsEnabled is true")
	}
}

// TestSetup_TracingEnabled_ConstructionDoesNotBlock verifies that building
// the OTLP exporter against an endpoint nothing is listening on doesn't
// itself error or hang — export failures happen async on flush/shutdown,
// not at construction. Verified directly rather than assumed, since a
// wrong assumption here would make every kurra startup with
// KURRA_TRACING_ENABLED=true fail if the collector isn't reachable yet.
func TestSetup_TracingEnabled_ConstructionDoesNotBlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	providers, shutdown, err := Setup(ctx, Config{
		ServiceName:    "kurra-test",
		ServiceVersion: "test",
		Environment:    "test",
		TracingEnabled: true,
		OTLPEndpoint:   "http://127.0.0.1:0", // nothing listens here
		SampleRatio:    1.0,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if providers.TracerProvider == nil {
		t.Fatal("TracerProvider is nil")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = shutdown(shutdownCtx) // a flush failure here is expected (nothing listening) — must not hang or panic
}
