package app

import (
	"errors"
	"io"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// flushPair returns a flushListener's accepted connection and the client's end of it. queued stands in for the kernel's
// count of data on a connection that the client has not acknowledged yet; set it before the listener sees a close.
func flushPair(t *testing.T, queued *atomic.Int64) (*flushListener, net.Conn, net.Conn) {
	t.Helper()
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := newFlushListener(inner)
	l.unsent = func(*net.TCPConn) (int, bool) { return int(queued.Load()), true }
	t.Cleanup(func() { _ = l.Close() })

	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- c
	}()
	client, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	server, ok := <-accepted
	if !ok {
		t.Fatal("accept failed")
	}
	if _, ok := server.(*flushConn); !ok {
		t.Fatalf("accepted a %T, want a *flushConn", server)
	}
	return l, server, client
}

func (l *flushListener) heldCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pending)
}

func waitReturns(l *flushListener, done <-chan struct{}) <-chan struct{} {
	ch := make(chan struct{})
	go func() { l.wait(done); close(ch) }()
	return ch
}

// Before the drain a close is a plain close, whatever is queued.
func TestFlushConn_ClosesAtOnceBeforeTheDrain(t *testing.T) {
	var queued atomic.Int64
	queued.Store(1 << 20)
	l, server, _ := flushPair(t, &queued)

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if n := l.heldCount(); n != 0 {
		t.Fatalf("%d connections held before the drain began", n)
	}
}

// With nothing queued, a close during the drain is a plain close too.
func TestFlushConn_ClosesAtOnceWhenNothingIsQueued(t *testing.T) {
	var queued atomic.Int64
	l, server, client := flushPair(t, &queued)
	l.beginDrain()

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if n := l.heldCount(); n != 0 {
		t.Fatalf("%d connections held with an empty queue", n)
	}
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, client); err != nil {
		t.Fatalf("client read ended with %v, want EOF", err)
	}
}

// During the drain, a connection with data still on its way is kept until the client has it, and wait does not return
// before; the client then sees a clean end, not a reset.
func TestFlushListener_HoldsAClosedConnectionUntilItsQueueIsEmpty(t *testing.T) {
	var queued atomic.Int64
	queued.Store(4 << 20)
	l, server, client := flushPair(t, &queued)
	l.beginDrain()

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if n := l.heldCount(); n != 1 {
		t.Fatalf("held = %d, want 1: the queue is not empty", n)
	}
	released := waitReturns(l, make(chan struct{}))
	select {
	case <-released:
		t.Fatal("wait returned while data was still queued for the client")
	case <-time.After(150 * time.Millisecond):
	}

	queued.Store(0)
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return after the queue emptied")
	}
	if n := l.heldCount(); n != 0 {
		t.Fatalf("held = %d after the queue emptied, want 0", n)
	}
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, client); err != nil {
		t.Fatalf("client read ended with %v, want EOF", err)
	}
}

// A queue the client never takes does not hold the shutdown past its window: wait returns when the window ends and the
// connection is released. (That the release is a reset needs real queued data; see the Linux test.)
func TestFlushListener_ReleasesAHeldConnectionAtTheDeadline(t *testing.T) {
	var queued atomic.Int64
	queued.Store(4 << 20)
	l, server, client := flushPair(t, &queued)
	l.beginDrain()
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	released := waitReturns(l, done)
	time.Sleep(100 * time.Millisecond)
	close(done)
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return at the deadline")
	}
	if n := l.heldCount(); n != 0 {
		t.Fatalf("held = %d after the deadline, want 0", n)
	}
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, client); err != nil && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("client read ended with %v, want an end or a reset", err)
	}
}

func TestFlushListener_NilDoesNothing(t *testing.T) {
	var l *flushListener
	l.beginDrain()
	l.wait(make(chan struct{})) // returns at once
}
