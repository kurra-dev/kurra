package app

import (
	"net"

	"golang.org/x/sys/unix"
)

// readUnsentBytes is the data on c that the client has not acknowledged yet:
// what is queued to send plus what is in flight. ok is false when the kernel
// can't say.
func readUnsentBytes(c *net.TCPConn) (n int, ok bool) {
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, false
	}
	var ioctlErr error
	if err := rc.Control(func(fd uintptr) { n, ioctlErr = unix.IoctlGetInt(int(fd), unix.SIOCOUTQ) }); err != nil || ioctlErr != nil {
		return 0, false
	}
	return n, true
}
