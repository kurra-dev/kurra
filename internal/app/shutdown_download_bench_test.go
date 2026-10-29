package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/loadtest"
)

const (
	// A download is benchDownloadChunks writes of benchDownloadChunk bytes,
	// one every benchDownloadPace: 6 MiB over about 4.8s, a slow client's
	// large artifact scaled down.
	benchDownloadChunk  = 32 << 10
	benchDownloadChunks = 192
	benchDownloadPace   = 25 * time.Millisecond
	// benchDownloadSIGTERM is how far into the downloads under way at the
	// switch SIGTERM arrives.
	benchDownloadSIGTERM = time.Second
	// benchDownloadTimeout is KURRA_SHUTDOWN_TIMEOUT for the run: less the 5s
	// flush reserve, a 2s listener drain, shorter than what is left of the
	// downloads in flight at SIGTERM.
	benchDownloadTimeout = "7s"
)

// BenchmarkRollingShutdownLongDownloads is a rolling update under long
// downloads: each call downloads a paced body of several seconds from one
// instance until, once half the calls have started, that instance is sent
// SIGTERM partway through the downloads it is serving; for benchPropagation
// after that, new connections still reach it, then they go to its
// replacement. errors/op is the share of downloads cut, completed-bytes/op
// what arrived in downloads that finished and cut-bytes/op what was sent for
// nothing. Each call takes seconds, so run it with a fixed count such as
// -benchtime=32x.
func BenchmarkRollingShutdownLongDownloads(b *testing.B) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	b.Run("workers=8", func(b *testing.B) { benchRollingShutdownDownloads(b, 8) })
}

func benchRollingShutdownDownloads(b *testing.B, workers int) {
	b.Setenv("KURRA_SHUTDOWN_ACCEPT_GRACE", benchAcceptGrace)
	b.Setenv("KURRA_SHUTDOWN_TIMEOUT", benchDownloadTimeout)
	cfg := config.Load()
	stopping, stoppingAddr := benchStartServer(b, pacedDownload())
	_, nextAddr := benchStartServer(b, pacedDownload())

	var target atomic.Pointer[string]
	target.Store(&stoppingAddr)
	dialer := &net.Dialer{Timeout: time.Second}
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: workers,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, *target.Load())
			},
		},
	}
	b.Cleanup(client.CloseIdleConnections)

	var (
		sent           atomic.Int64
		completed, cut loadtest.Counter
		sigterm        sync.Once
		drained        = make(chan struct{})
	)
	half := int64(b.N/2) + 1
	loadtest.Run(b, workers, func(ctx context.Context) error {
		if sent.Add(1) == half {
			sigterm.Do(func() {
				time.AfterFunc(benchDownloadSIGTERM, func() {
					go func() {
						defer close(drained)
						drainListeners(cfg, newShutdownClock(shutdownBudget(cfg)), stopping)
					}()
					time.AfterFunc(benchPropagation, func() { target.Store(&nextAddr) })
				})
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
		n, err := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		if err != nil {
			cut.Add(n)
			return err
		}
		completed.Add(n)
		return nil
	})
	completed.ReportPerOp(b, "completed-bytes/op")
	cut.ReportPerOp(b, "cut-bytes/op")
	<-drained
}

// pacedDownload answers every request with a body of known length written in
// paced chunks, the way a slow client draws a large artifact.
func pacedDownload() http.Handler {
	chunk := make([]byte, benchDownloadChunk)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(benchDownloadChunk*benchDownloadChunks))
		t := time.NewTicker(benchDownloadPace)
		defer t.Stop()
		for range benchDownloadChunks {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-t.C:
			}
		}
	})
}
