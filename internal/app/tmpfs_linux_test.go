package app

import (
	"os"
	"testing"
)

func TestOnTmpfs(t *testing.T) {
	if _, ok := onTmpfs("/no/such/dir"); ok {
		t.Error("a missing path reported a filesystem")
	}
	if _, err := os.Stat("/dev/shm"); err != nil {
		t.Skip("no /dev/shm here")
	}
	if inMemory, ok := onTmpfs("/dev/shm"); !ok || !inMemory {
		t.Errorf("/dev/shm: inMemory %v ok %v, want tmpfs", inMemory, ok)
	}
}
