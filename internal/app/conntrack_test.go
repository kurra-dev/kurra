package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

// serveStreaming serves a response that never ends, written in chunks as fast as the client takes them.
func serveStreaming(t *testing.T, tracked bool) (*listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 64<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})}
	l := &listener{srv: srv, errc: make(chan error, 1), forcedMsg: "test listener forced closed"}
	if tracked {
		l.conns = trackConns(srv)
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			l.errc <- err
			return
		}
		l.errc <- nil
	}()
	return l, ln.Addr().String()
}

// forceCloseWhileStreaming starts a download, lets the client stop reading so the server's send buffer fills, forces
// the drain window to end and returns how the client's connection ended.
func forceCloseWhileStreaming(t *testing.T, tracked bool) error {
	t.Helper()
	l, addr := serveStreaming(t, tracked)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1024)); err != nil {
		t.Fatalf("no response: %v", err)
	}
	time.Sleep(300 * time.Millisecond) // the client reads nothing more: the server's queue fills

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if clean := shutdownListeners(ctx, l); clean {
		t.Fatal("the streaming request drained inside the window, so nothing was forced closed")
	}

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, err = io.Copy(io.Discard, conn)
	return err
}

// A connection still open when the drain window ends is reset, so a client that is slow to read learns at once
// instead of waiting on a connection whose unsent data and FIN may never arrive.
func TestShutdownListeners_ResetsAConnectionStillStreamingAtTheDeadline(t *testing.T) {
	if err := forceCloseWhileStreaming(t, true); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("client's read ended with %v, want a connection reset", err)
	}
}

// Without the tracker the connection is closed plainly, and the client reads what was queued and then EOF: the
// difference the reset makes.
func TestShutdownListeners_AnUntrackedConnectionIsClosedPlainly(t *testing.T) {
	if err := forceCloseWhileStreaming(t, false); err != nil {
		t.Fatalf("client's read ended with %v, want a plain EOF", err)
	}
}

func TestConnTracker_NilResetsNothing(t *testing.T) {
	var tr *connTracker
	tr.resetOnClose() // must not panic
}
