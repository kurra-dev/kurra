package app

import (
	"net"
	"net/http"
	"sync"
)

// connTracker remembers a server's open connections, so the ones still open
// when the drain window ends can be reset instead of closed.
//
// A plain close of a connection with a large unsent backlog (a client reading
// a big blob slowly) leaves the kernel to deliver the queue and then the FIN.
// When the pod's network namespace goes away first, the client receives
// neither and waits on a connection that is dead until its keepalive gives up,
// minutes later. A reset reaches it at once.
type connTracker struct {
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

// trackConns installs a tracker on srv. It must run before srv starts serving.
func trackConns(srv *http.Server) *connTracker {
	t := &connTracker{conns: make(map[net.Conn]struct{})}
	prev := srv.ConnState
	srv.ConnState = func(c net.Conn, s http.ConnState) {
		t.mu.Lock()
		switch s {
		case http.StateNew:
			t.conns[c] = struct{}{}
		case http.StateHijacked, http.StateClosed:
			delete(t.conns, c)
		}
		t.mu.Unlock()
		if prev != nil {
			prev(c, s)
		}
	}
	return t
}

// resetOnClose makes closing every tracked connection send a reset: it drops
// what is still queued and tells the peer now. A nil tracker does nothing.
func (t *connTracker) resetOnClose() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for c := range t.conns {
		if tc := tcpConn(c); tc != nil {
			_ = tc.SetLinger(0)
		}
	}
}

// tcpConn is the TCP connection under c, through any TLS layer; nil if there is none.
func tcpConn(c net.Conn) *net.TCPConn {
	for c != nil {
		switch x := c.(type) {
		case *net.TCPConn:
			return x
		case *flushConn:
			return x.TCPConn
		case interface{ NetConn() net.Conn }:
			c = x.NetConn()
		default:
			return nil
		}
	}
	return nil
}
