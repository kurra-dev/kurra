package cache

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// namesFor allows every name and has popular names for the ecosystems it lists.
type namesFor map[string]bool

func (namesFor) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (n namesFor) HasReputationData(ecosystem string) bool { return n[ecosystem] }

// allowAll (robustness_test.go) is a ReputationChecker that does not say what it
// covers.

func TestGateway_ReputationHasData(t *testing.T) {
	var gw Gateway
	if has, known := gw.ReputationHasData("npm"); has || known {
		t.Errorf("no checker: (%v, %v), want (false, false)", has, known)
	}
	gw.Reputation = allowAll{}
	if has, known := gw.ReputationHasData("npm"); has || known {
		t.Errorf("a checker that does not say: (%v, %v), want unknown", has, known)
	}
	gw.Reputation = namesFor{"npm": true}
	if has, known := gw.ReputationHasData("npm"); !has || !known {
		t.Errorf("npm: (%v, %v), want (true, true)", has, known)
	}
	if has, known := gw.ReputationHasData("cargo"); has || !known {
		t.Errorf("cargo: (%v, %v), want (false, true)", has, known)
	}
}

// A name let through because there was nothing to compare it with is marked on
// the check's span and counted, from the API's check and the fetch's alike; a
// name that was compared is marked as such and not counted.
func TestGateway_ReputationWithoutDataIsMarkedAndCounted(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	defer func() { _ = mp.Shutdown(context.Background()) }()

	gw := New(registry.NewManager(), storagetest.Shared{Store: memstore.New()}, WithObservability(tp, mp))
	gw.Reputation = namesFor{"npm": true}
	principal := auth.Principal{TenantID: "t1"}

	check := func(ecosystem string) {
		art := registry.Artifact{Ecosystem: ecosystem, Name: "left-pad"}
		if v, err := gw.CheckReputation(context.Background(), principal, art); err != nil || v.Decision != policy.Allow {
			t.Fatalf("CheckReputation(%s) = %+v, %v", ecosystem, v, err)
		}
		if err := gw.checkReputation(context.Background(), principal, art); err != nil {
			t.Fatalf("checkReputation(%s) = %v", ecosystem, err)
		}
	}
	check("npm")
	check("cargo")
	check("cargo")

	available := map[string][]bool{}
	for _, s := range spans.Ended() {
		if s.Name() != "cache.check_reputation" {
			continue
		}
		var eco string
		var avail, ok bool
		for _, kv := range s.Attributes() {
			switch kv.Key {
			case "ecosystem":
				eco = kv.Value.AsString()
			case "reputation.data_available":
				avail, ok = kv.Value.AsBool(), true
			}
		}
		if !ok {
			t.Errorf("a %s check span has no reputation.data_available", eco)
		}
		available[eco] = append(available[eco], avail)
	}
	if got := available["npm"]; len(got) != 2 || !got[0] || !got[1] {
		t.Errorf("npm spans = %v, want both data_available=true", got)
	}
	if got := available["cargo"]; len(got) != 4 || got[0] || got[1] || got[2] || got[3] {
		t.Errorf("cargo spans = %v, want four with data_available=false", got)
	}

	rm := collectMetrics(t, reader)
	var cargo, npm int64
	for _, dp := range sumDataPoints(t, rm, "cache.reputation_unchecked") {
		eco, _ := attrString(dp, "ecosystem")
		switch eco {
		case "cargo":
			cargo += dp.Value
		case "npm":
			npm += dp.Value
		}
	}
	if cargo != 4 || npm != 0 {
		t.Errorf("unchecked counter: cargo=%d npm=%d, want cargo=4 npm=0", cargo, npm)
	}
}

// A checker that does not report coverage records nothing extra.
func TestGateway_ReputationWithoutCoverageInfoRecordsNothing(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	defer func() { _ = mp.Shutdown(context.Background()) }()

	gw := New(registry.NewManager(), storagetest.Shared{Store: memstore.New()}, WithObservability(tp, mp))
	gw.Reputation = allowAll{}
	if _, err := gw.CheckReputation(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "cargo", Name: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range spans.Ended() {
		for _, kv := range s.Attributes() {
			if kv.Key == attribute.Key("reputation.data_available") {
				t.Errorf("span %s carries reputation.data_available without a checker that reports it", s.Name())
			}
		}
	}
	if dps := sumDataPoints(t, collectMetrics(t, reader), "cache.reputation_unchecked"); len(dps) != 0 {
		t.Errorf("unchecked counter has %d data points, want none", len(dps))
	}
}

func collectMetrics(t *testing.T, r *sdkmetric.ManualReader) *metricdata.ResourceMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	return &rm
}
