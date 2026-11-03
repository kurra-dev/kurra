//go:build unix

package main

import (
	"os"
	"syscall"
)

// matchOwner gives path the owner of dir. devseed runs as root in its
// container and writes the token file into the checkout bind-mounted at its
// working directory; on a Linux host the file would otherwise belong to root
// and be unreadable to the user running `make dev-up`. Docker Desktop maps
// ownership on its own, so a refusal there changes nothing.
func matchOwner(path, dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(sys.Uid), int(sys.Gid))
}
