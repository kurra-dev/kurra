package registry

import (
	"syscall"
	"time"
)

// tcpUserTimeout is how long data sent on an upstream or storage connection
// may go unacknowledged before the kernel drops the connection, so a peer
// that vanished is noticed in a minute rather than after the kernel's
// retransmissions run out (around a quarter of an hour on Linux).
const tcpUserTimeout = 60 * time.Second

// DialControl is the net.Dialer Control every upstream and storage dial uses:
// it sets TCP_USER_TIMEOUT where the platform has it, and is nil elsewhere.
var DialControl func(network, address string, c syscall.RawConn) error = userTimeoutControl(tcpUserTimeout)
