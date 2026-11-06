package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

// The metadata client's requests go through the gateway: a 429 opens the
// backoff window, and the next request is refused without reaching upstream.
func TestHomebrewMetadataClient_GoesThroughTheGateway(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	shared := srv.Client()
	shared.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
	c := newHomebrewMetadataClient(cache.New(nil), shared, homebrewMetadataTimeout)
	c.BaseURL = srv.URL + "/"
	if c.HTTP == shared || c.HTTP.Transport != shared.Transport || c.HTTP.Timeout != homebrewMetadataTimeout {
		t.Fatal("the metadata client must be a copy over the shared transport")
	}
	if c.HTTP.CheckRedirect == nil || !errors.Is(c.HTTP.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Error("the metadata client must refuse every redirect")
	}

	ctx := context.Background()
	if _, err := c.Fetch(ctx, homebrewpackage.FormulaFile, ""); err == nil {
		t.Fatal("a 429 was not an error")
	}
	_, err := c.Fetch(ctx, homebrewpackage.FormulaFile, "")
	if err == nil || hits.Load() != 1 {
		t.Fatalf("second fetch: %v after %d upstream requests; want it refused by the backoff window", err, hits.Load())
	}
}

func TestNewHomebrewSeedExtension_RegistersTheJob(t *testing.T) {
	reg := jobqueue.NewRegistry()
	if err := newHomebrewSeedExtension(reg, nil, &homebrewpackage.MetadataClient{}, &homebrewpackage.MetadataClient{}, homebrewIndexFetcher{}, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{(homebrewpackage.SeedArgs{}).Kind(), (homebrewpackage.AdvisoryArgs{}).Kind()} {
		var found bool
		for _, k := range reg.Kinds() {
			if k.Kind != kind {
				continue
			}
			found = true
			if k.Timeout >= jobRescueStuckAfter {
				t.Errorf("%s: timeout %s is not below the %s rescue window", kind, k.Timeout, jobRescueStuckAfter)
			}
		}
		if !found {
			t.Fatalf("%s is not registered", kind)
		}
		// Short enough that a first homebrew registry is seeded within minutes;
		// the job fetches only when its last fetch is an hour old.
		if p, ok := reg.PeriodicByKind(kind); !ok || p.Interval != homebrewpackage.CheckInterval {
			t.Errorf("%s: periodic = %+v, %v; want every %s", kind, p, ok, homebrewpackage.CheckInterval)
		}
	}
}
