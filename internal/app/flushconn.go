package app

import (
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// flushPoll is how often a connection held open at shutdown is checked for
// data still on its way to the client.
const flushPoll = 20 * time.Millisecond

// flushListener wraps a TCP listener so that, once the drain has begun, a
// connection the server closes while data is still queued for the client is
// held open until the client has taken that data.
//
// A handler returns when its last byte is in the kernel's send queue, not when
// the client has it. A client reading a large file slowly can still be several
// megabytes behind, and a pod that exits then takes that queue with it: the
// network namespace goes away before the kernel has sent it, and the client is
// left a few megabytes short of a response the server logged as complete, with
// neither the data nor a FIN or reset.
type flushListener struct {
	net.Listener
	draining atomic.Bool
	// unsent reads how much data on a connection the client has not
	// acknowledged yet; a test can stand in for the kernel.
	unsent func(*net.TCPConn) (n int, ok bool)

	mu      sync.Mutex
	pending map[*flushConn]struct{}
}

func newFlushListener(ln net.Listener) *flushListener {
	return &flushListener{Listener: ln, unsent: readUnsentBytes, pending: make(map[*flushConn]struct{})}
}

func (l *flushListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		return &flushConn{TCPConn: tc, l: l}, nil
	}
	return c, nil
}

// beginDrain makes every connection closed from now on wait for its queue. A
// nil listener does nothing.
func (l *flushListener) beginDrain() {
	if l != nil {
		l.draining.Store(true)
	}
}

// wait returns once no closed connection has data left in flight, or when done
// is closed, when the ones that do are reset: the client then fails at once
// instead of waiting on a connection that will never finish. A nil listener
// returns at once.
func (l *flushListener) wait(done <-chan struct{}) {
	if l == nil {
		return
	}
	t := time.NewTicker(flushPoll)
	defer t.Stop()
	for {
		l.mu.Lock()
		n := len(l.pending)
		l.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-done:
			l.reset()
			return
		case <-t.C:
		}
	}
}

// reset closes every held connection with a reset.
func (l *flushListener) reset() {
	l.mu.Lock()
	held := make([]*flushConn, 0, len(l.pending))
	for c := range l.pending {
		held = append(held, c)
	}
	l.mu.Unlock()
	for _, c := range held {
		_ = c.TCPConn.SetLinger(0)
		c.release()
	}
}

// flushConn is a TCP connection that, once the listener is draining, stays open
// after Close until the kernel has delivered what is queued on it.
type flushConn struct {
	*net.TCPConn
	l    *flushListener
	once sync.Once
}

// Close closes the connection, or, while draining and with data still queued,
// sends the FIN after that data and keeps the socket until the client has it.
func (c *flushConn) Close() error {
	if !c.l.draining.Load() {
		return c.TCPConn.Close()
	}
	if n, ok := c.l.unsent(c.TCPConn); !ok || n == 0 {
		return c.TCPConn.Close()
	}
	_ = c.TCPConn.CloseWrite()
	c.l.mu.Lock()
	c.l.pending[c] = struct{}{}
	c.l.mu.Unlock()
	go c.hold()
	return nil
}

// hold waits for the queue to empty, then closes.
func (c *flushConn) hold() {
	t := time.NewTicker(flushPoll)
	defer t.Stop()
	for range t.C {
		if n, ok := c.l.unsent(c.TCPConn); ok && n > 0 {
			continue
		}
		c.release()
		return
	}
}

// release closes the socket and stops holding it. It is safe to call twice.
func (c *flushConn) release() {
	c.once.Do(func() {
		_ = c.TCPConn.Close()
		c.l.mu.Lock()
		delete(c.l.pending, c)
		c.l.mu.Unlock()
	})
}
