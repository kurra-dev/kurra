package app

import (
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

// backedUpPair returns a connection from a flushListener whose send queue holds data the client is not reading, and the
// client's end of it.
func backedUpPair(t *testing.T) (*flushListener, *flushConn, net.Conn) {
	t.Helper()
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := newFlushListener(inner)
	t.Cleanup(func() { _ = l.Close() })
	accepted := make(chan *flushConn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		accepted <- c.(*flushConn)
	}()
	client, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	server := <-accepted

	// The client reads nothing, so what the server writes backs up in its send queue.
	go func() { _, _ = server.Write(make([]byte, 64<<20)) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if n, ok := readUnsentBytes(server.TCPConn); !ok {
			t.Fatal("the kernel could not report the send queue")
		} else if n > 0 {
			return l, server, client
		}
		if time.Now().After(deadline) {
			t.Fatal("no data ever showed as queued for a client that reads nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Once the client takes everything, the kernel reports an empty queue.
func TestReadUnsentBytes_EmptiesWhenTheClientReads(t *testing.T) {
	_, server, client := backedUpPair(t)

	go func() { _, _ = io.Copy(io.Discard, client) }()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if n, ok := readUnsentBytes(server.TCPConn); ok && n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the send queue never emptied after the client read everything")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// With real unsent data, a connection the server closed during the drain is held, and at the end of the window it is
// reset: the client's read fails with a reset instead of ending quietly short of the data.
func TestFlushListener_ResetsUnsentDataAtTheDeadline(t *testing.T) {
	l, server, client := backedUpPair(t)
	l.beginDrain()
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if n := l.heldCount(); n != 1 {
		t.Fatalf("held = %d, want 1: data is still queued", n)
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

	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, client); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("client read ended with %v, want a connection reset", err)
	}
}
