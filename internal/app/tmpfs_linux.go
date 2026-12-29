package app

import "golang.org/x/sys/unix"

// onTmpfs reports whether path is on tmpfs; ok is false when it can't tell.
func onTmpfs(path string) (inMemory, ok bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false, false
	}
	return st.Type == unix.TMPFS_MAGIC, true
}
