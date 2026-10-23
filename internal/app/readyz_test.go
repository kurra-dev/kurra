package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/uptrace/bun"
)

func readyzStatus(t *testing.T, r *readiness) (int, string) {
	t.Helper()
	router := api.NewRouter(api.Deps{Registry: registry.NewManager(), Readiness: r})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestReadyz_ThroughTheRouter(t *testing.T) {
	p := &fakePinger{}
	r, clk := newTestReadiness(p)

	if code, body := readyzStatus(t, r); code != http.StatusOK || body != `{"status":"ok"}` {
		t.Fatalf("healthy: %d %s", code, body)
	}

	// A failing ping reports 503 and never leaks the driver's error text.
	p.setErr(errors.New("dial tcp 10.0.0.5:5432: connection refused"))
	clk.advance(readinessCacheTTL)
	code, body := readyzStatus(t, r)
	if code != http.StatusServiceUnavailable || body != `{"status":"unavailable"}` {
		t.Fatalf("ping failure: %d %s", code, body)
	}
	if strings.Contains(body, "10.0.0.5") || strings.Contains(body, "refused") {
		t.Fatalf("error text leaked: %s", body)
	}

	p.setErr(nil)
	clk.advance(readinessCacheTTL)
	if code, _ := readyzStatus(t, r); code != http.StatusOK {
		t.Fatalf("recovered: %d", code)
	}

	calls := p.calls.Load()
	r.beginDrain()
	if code, body := readyzStatus(t, r); code != http.StatusServiceUnavailable || body != `{"status":"unavailable"}` {
		t.Fatalf("draining: %d %s", code, body)
	}
	if p.calls.Load() != calls {
		t.Fatal("a draining process must not ping")
	}
}

var _ api.ReadinessChecker = (*readiness)(nil)

// *bun.DB, the database Run hands to newReadiness, must satisfy pinger.
var _ pinger = (*bun.DB)(nil)
