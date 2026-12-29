//go:build !linux

package app

// onTmpfs can't tell outside Linux.
func onTmpfs(string) (inMemory, ok bool) { return false, false }
