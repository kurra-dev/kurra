//go:build !linux

package app

import "net"

// readUnsentBytes reports that the send queue can't be read here, so a
// connection closes at once, as it always did.
func readUnsentBytes(*net.TCPConn) (int, bool) { return 0, false }
