package app

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/kev"
)

func TestNewKEVHTTPClient_SharesTheGuardedTransportAndRefusesRedirects(t *testing.T) {
	shared := &http.Client{Transport: http.DefaultTransport, Timeout: time.Second}
	shared.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }

	c := newKEVHTTPClient(shared)
	if c == shared || c.Transport != shared.Transport {
		t.Fatal("the feed client must be a copy over the shared transport")
	}
	if c.Timeout != kevFeedTimeout {
		t.Errorf("timeout = %s", c.Timeout)
	}
	if c.CheckRedirect == nil || !errors.Is(c.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Error("the feed client must refuse every redirect")
	}
	if shared.Timeout != time.Second || shared.CheckRedirect == nil || shared.CheckRedirect(nil, nil) != nil {
		t.Error("building the feed client changed the shared one")
	}
}

func TestNewKEVSyncExtension_RegistersTheJob(t *testing.T) {
	reg := jobqueue.NewRegistry()
	if err := newKEVSyncExtension(reg, nil, http.DefaultClient, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, k := range reg.Kinds() {
		if k.Kind != (kev.SyncArgs{}).Kind() {
			continue
		}
		found = true
		if k.Timeout != 5*time.Minute || k.Timeout >= jobRescueStuckAfter {
			t.Errorf("timeout = %s, want 5m and below the %s rescue window", k.Timeout, jobRescueStuckAfter)
		}
	}
	if !found {
		t.Fatal("kev.sync is not registered")
	}
	if p, ok := reg.PeriodicByKind((kev.SyncArgs{}).Kind()); !ok || p.Interval != 4*time.Hour {
		t.Errorf("periodic = %+v, %v; want every 4h", p, ok)
	}
}
