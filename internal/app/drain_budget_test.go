package app

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/config"
)

// A 2s transfer: longer than the shortest window a listener gets, flushFloor,
// which is what a KURRA_SHUTDOWN_TIMEOUT of flushReserve plus a little leaves.
const (
	pacedChunks = 80
	pacedPace   = 25 * time.Millisecond
	pacedChunk  = 16 << 10
)

// pacedHandler sends pacedChunks writes of pacedChunk bytes, one every
// pacedPace, with the length declared, and closes started after the first.
func pacedHandler(started chan<- struct{}) http.Handler {
	chunk := make([]byte, pacedChunk)
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(pacedChunks*pacedChunk))
		for i := range pacedChunks {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			if i == 0 {
				close(started)
			}
			time.Sleep(pacedPace)
		}
	})
}

// download fetches url whole and reports an error for anything short.
func download(url string) error {
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	n, err := io.Copy(io.Discard, resp.Body)
	if err == nil && n != pacedChunks*pacedChunk {
		err = fmt.Errorf("got %d of %d bytes", n, pacedChunks*pacedChunk)
	}
	return err
}

// A transfer longer than KURRA_SHUTDOWN_TIMEOUT's window finishes within the
// drain timeout, while new connections are refused once the grace is over.
func TestDrainListeners_ATransferFinishesWithinTheDrainTimeout(t *testing.T) {
	const grace = 100 * time.Millisecond
	started := make(chan struct{})
	l, addr := serveDraining(t, pacedHandler(started))
	cfg := config.Config{
		ShutdownAcceptGrace:  grace,
		ShutdownTimeout:      flushReserve + 200*time.Millisecond,
		ShutdownDrainTimeout: 5 * time.Second,
	}

	got := make(chan error, 1)
	go func() { got <- download("http://" + addr + "/") }()
	<-started
	start := time.Now()
	drained := make(chan bool, 1)
	go func() { drained <- drainListeners(cfg, newShutdownClock(jobsBudget(cfg)), l) }()

	time.Sleep(grace + 100*time.Millisecond)
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("a new connection was accepted after the grace")
	}
	if err := <-got; err != nil {
		t.Fatalf("the transfer in flight at SIGTERM: %v", err)
	}
	if clean := <-drained; !clean {
		t.Fatal("drainListeners = false, want a clean drain")
	}
	if took, old := time.Since(start), grace+max(briefDrain(cfg), flushFloor); took <= old {
		t.Fatalf("the drain took %v, within the %v the timeout alone gives: the transfer did not need the drain timeout", took, old)
	}
}

// What is still open when the drain timeout runs out is reset, as before.
func TestDrainListeners_ResetsWhatOutlastsTheDrainTimeout(t *testing.T) {
	const drain = 1500 * time.Millisecond
	l, addr := serveStreaming(t, true)
	conn := startStalledDownload(t, addr)
	cfg := config.Config{ShutdownTimeout: flushReserve + 100*time.Millisecond, ShutdownDrainTimeout: drain}

	start := time.Now()
	if clean := drainListeners(cfg, newShutdownClock(jobsBudget(cfg)), l); clean {
		t.Fatal("drainListeners = true with a stream that never ends")
	}
	if took := time.Since(start); took < drain || took > drain+2*time.Second {
		t.Fatalf("drainListeners returned after %v, want about the %v drain timeout", took, drain)
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, conn); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("client's read ended with %v, want a connection reset", err)
	}
}

// A brief listener keeps KURRA_SHUTDOWN_TIMEOUT's window: its stuck request is
// reset while a download on the data plane still runs, and that one finishes.
func TestDrainListeners_ABriefListenerKeepsTheShortWindow(t *testing.T) {
	started := make(chan struct{})
	data, dataAddr := serveDraining(t, pacedHandler(started))
	brief, briefAddr := serveStreaming(t, true)
	brief.brief = true
	cfg := config.Config{
		ShutdownTimeout:      flushReserve + 200*time.Millisecond,
		ShutdownDrainTimeout: 5 * time.Second,
	}

	got := make(chan error, 1)
	go func() { got <- download("http://" + dataAddr + "/") }()
	<-started
	stuck := startStalledDownload(t, briefAddr)
	drained := make(chan bool, 1)
	go func() { drained <- drainListeners(cfg, newShutdownClock(jobsBudget(cfg)), data, brief) }()

	// The client stays stalled until the server has closed the connection: a
	// reset that crosses a live stream can be dropped by the client, and
	// nothing resends it.
	waitClosed(t, brief, 5*time.Second)
	select {
	case err := <-got:
		t.Fatalf("the download ended (%v) before the brief listener's window did", err)
	default:
	}
	_ = stuck.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, stuck); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("the brief listener's stuck request ended with %v, want a connection reset", err)
	}
	if err := <-got; err != nil {
		t.Fatalf("the download on the data plane: %v", err)
	}
	if clean := <-drained; clean {
		t.Fatal("drainListeners = true, though the brief listener was forced closed")
	}
}

// waitClosed waits until l's server has closed every connection it tracks.
func waitClosed(t *testing.T, l *listener, within time.Duration) {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(10 * time.Millisecond) {
		l.conns.mu.Lock()
		n := len(l.conns.conns)
		l.conns.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%d connections still open %v after the drain began", n, within)
		}
	}
}

// startStalledDownload opens a never-ending download on addr and stops reading
// it, so the server's queue fills.
func startStalledDownload(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1024)); err != nil {
		t.Fatalf("no response: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	return conn
}
