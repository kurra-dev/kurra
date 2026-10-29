package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/loadtest"
)

const (
	// benchPropagation is how long after SIGTERM new connections still reach
	// the stopping instance: the time a load balancer takes to drop it.
	benchPropagation = 100 * time.Millisecond
	// benchAcceptGrace stands in for the accept grace, scaled down with the
	// propagation delay so a run stays short.
	benchAcceptGrace = "300ms"
	// benchRetryPause is how long a client waits after a failed request
	// before its next one.
	benchRetryPause = 5 * time.Millisecond
)

// BenchmarkRollingShutdown is a rolling update seen from the clients: a closed
// loop of requests reaches one instance until, halfway through the run, that
// instance is sent SIGTERM; for benchPropagation after that, new connections
// still reach it, then they go to its replacement. Keep-alive connections stay
// with the instance they were opened to. errors/op is the share of requests
// that failed across the switch. Each run waits for the stopping instance's
// drain, so a fixed iteration count such as -benchtime=5000x keeps it short.
func BenchmarkRollingShutdown(b *testing.B) {
	// The startup and shutdown log lines would split the benchmark's output.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	for _, workers := range []int{16, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) { benchRollingShutdown(b, workers) })
	}
}

func benchRollingShutdown(b *testing.B, workers int) {
	b.Setenv("KURRA_SHUTDOWN_ACCEPT_GRACE", benchAcceptGrace)
	cfg := config.Load()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	stopping, stoppingAddr := benchStartServer(b, ok)
	_, nextAddr := benchStartServer(b, ok)

	var target atomic.Pointer[string]
	target.Store(&stoppingAddr)
	dialer := &net.Dialer{Timeout: time.Second}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: workers,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, *target.Load())
			},
		},
	}
	b.Cleanup(client.CloseIdleConnections)

	var (
		sent    atomic.Int64
		sigterm sync.Once
		drained = make(chan struct{})
	)
	half := int64(b.N/2) + 1
	loadtest.Run(b, workers, func(ctx context.Context) error {
		if sent.Add(1) == half {
			sigterm.Do(func() {
				go func() {
					defer close(drained)
					drainListeners(cfg, newShutdownClock(cfg.ShutdownTimeout), stopping)
				}()
				time.AfterFunc(benchPropagation, func() { target.Store(&nextAddr) })
			})
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://kurra.test/", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			time.Sleep(benchRetryPause)
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	})
	<-drained
}

// benchStartServer starts a server with startServer, the way run does, on a
// free loopback port.
func benchStartServer(b *testing.B, h http.Handler) (*listener, string) {
	b.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: readHeaderTimeout}
	conns := trackConns(srv)
	errc, flush := startServer(srv, "bench", "test", false, "", "")
	if flush == nil {
		b.Fatal(<-errc)
	}
	l := &listener{srv: srv, errc: errc, conns: conns, flush: flush, forcedMsg: "bench listener forced closed"}
	b.Cleanup(func() {
		_ = srv.Close()
	})
	return l, addr
}
