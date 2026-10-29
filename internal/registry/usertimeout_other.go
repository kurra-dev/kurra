//go:build !linux

package registry

import (
	"syscall"
	"time"
)

// userTimeoutControl is nil: TCP_USER_TIMEOUT is Linux's.
func userTimeoutControl(time.Duration) func(network, address string, c syscall.RawConn) error {
	return nil
}
