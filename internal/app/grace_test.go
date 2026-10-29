package app

import (
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
)

// serveDraining starts h the way startServer does, on a flushListener with a
// connection tracker, and returns its listener and address.
func serveDraining(t *testing.T, h http.Handler) (*listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer("", h, config.Config{HTTPIdleTimeout: time.Minute, HTTPMaxHeaderBytes: config.DefaultHTTPMaxHeaderBytes})
	l := &listener{srv: srv, errc: make(chan error, 1), conns: trackConns(srv), flush: newFlushListener(ln), forcedMsg: "test listener forced closed"}
	go func() {
		if err := srv.Serve(l.flush); err != nil && !errors.Is(err, http.ErrServerClosed) {
			l.errc <- err
			return
		}
		l.errc <- nil
	}()
	t.Cleanup(func() { _ = srv.Close() })
	return l, ln.Addr().String()
}

// getOnce sends one request on a new connection of a client that would keep
// it alive, and returns the status, the body and whether the server closed it.
func getOnce(t *testing.T, url string) (status int, body string, closed bool, err error) {
	t.Helper()
	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(url)
	if err != nil {
		return 0, "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Close, err
}

func TestDrainListeners_AcceptsDuringTheGraceWithReadinessFailing(t *testing.T) {
	const grace = 400 * time.Millisecond
	ready := newReadiness(&fakePinger{})
	slowStarted, slowRelease := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Ready(r.Context()) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		close(slowStarted)
		<-slowRelease
		_, _ = io.WriteString(w, strings.Repeat("x", 1<<20))
	})
	l, addr := serveDraining(t, mux)
	base := "http://" + addr

	if status, _, closed, err := getOnce(t, base+"/"); err != nil || status != http.StatusOK || closed {
		t.Fatalf("before shutdown: status %d, closed %v, err %v; want 200 on a kept-alive connection", status, closed, err)
	}

	cfg := config.Config{ShutdownTimeout: 10 * time.Second, ShutdownAcceptGrace: grace}
	start := time.Now()
	ready.beginDrain() // what run does first on SIGTERM
	drained := make(chan bool, 1)
	go func() { drained <- drainListeners(cfg, newShutdownClock(shutdownBudget(cfg)), l) }()

	// Inside the grace: unready, yet new connections are served, each closed
	// after its response.
	time.Sleep(grace / 8)
	if status, _, _, err := getOnce(t, base+"/readyz"); err != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("readiness during the grace: status %d, err %v; want 503", status, err)
	}
	for range 3 {
		status, body, closed, err := getOnce(t, base+"/")
		if err != nil || status != http.StatusOK || body != "ok" {
			t.Fatalf("request during the grace: status %d, body %q, err %v; want 200", status, body, err)
		}
		if !closed {
			t.Fatal("a response during the grace kept its connection alive; want Connection: close")
		}
	}
	if l.flush.draining.Load() {
		t.Fatal("the flush listener is draining during the grace; the drain begins after it")
	}

	// A transfer that starts inside the grace and ends after it is drained,
	// not cut.
	slow := make(chan error, 1)
	go func() {
		_, body, _, err := getOnce(t, base+"/slow")
		if err == nil && len(body) != 1<<20 {
			err = errors.New("short body")
		}
		slow <- err
	}()
	<-slowStarted
	time.Sleep(time.Until(start.Add(grace + grace/2)))

	// After the grace: no new connections, the in-flight transfer still runs.
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("a new connection was accepted after the grace")
	}
	if !l.flush.draining.Load() {
		t.Fatal("the flush listener is not draining after the grace")
	}
	select {
	case <-drained:
		t.Fatal("drainListeners returned with a transfer in flight")
	default:
	}
	close(slowRelease)
	if err := <-slow; err != nil {
		t.Fatalf("the transfer in flight across the grace: %v", err)
	}
	if clean := <-drained; !clean {
		t.Fatal("drainListeners = false, want a clean drain")
	}
	if took := time.Since(start); took < grace {
		t.Fatalf("shutdown took %v, less than the %v grace", took, grace)
	}
}

func TestDrainListeners_NoGraceClosesAtOnce(t *testing.T) {
	l, addr := serveDraining(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	cfg := config.Config{ShutdownTimeout: 10 * time.Second}
	start := time.Now()
	if !drainListeners(cfg, newShutdownClock(shutdownBudget(cfg)), l) {
		t.Fatal("drainListeners = false, want a clean drain")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("an idle listener with no grace took %v to stop", took)
	}
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("still accepting after the drain")
	}
}
