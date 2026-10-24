package app

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/epss"
	"github.com/kurra-dev/kurra/internal/jobqueue"
)

func TestNewEPSSHTTPClient_SharesTheGuardedTransport(t *testing.T) {
	shared := &http.Client{Transport: http.DefaultTransport, Timeout: time.Second}
	shared.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }

	c := newEPSSHTTPClient(shared)
	if c == shared || c.Transport != shared.Transport {
		t.Fatal("the feed client must be a copy over the shared transport")
	}
	if c.Timeout != epssFeedTimeout {
		t.Errorf("timeout = %s", c.Timeout)
	}
	if c.CheckRedirect == nil {
		t.Error("the feed client needs its own redirect policy")
	}
	if shared.Timeout != time.Second || shared.CheckRedirect == nil {
		t.Error("building the feed client changed the shared one")
	}
}

func TestNewEPSSSyncExtension_RegistersTheJob(t *testing.T) {
	reg := jobqueue.NewRegistry()
	if err := newEPSSSyncExtension(reg, nil, http.DefaultClient, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, k := range reg.Kinds() {
		if k.Kind != (epss.SyncArgs{}).Kind() {
			continue
		}
		found = true
		if k.Timeout != 15*time.Minute || k.Timeout >= jobRescueStuckAfter {
			t.Errorf("timeout = %s, want 15m and below the %s rescue window", k.Timeout, jobRescueStuckAfter)
		}
	}
	if !found {
		t.Fatal("epss.sync is not registered")
	}
	if p, ok := reg.PeriodicByKind((epss.SyncArgs{}).Kind()); !ok || p.Interval != 6*time.Hour {
		t.Errorf("periodic = %+v, %v; want every 6h", p, ok)
	}
}
