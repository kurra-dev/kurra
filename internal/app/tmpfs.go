package app

import (
	"log/slog"
	"os"
)

// warnIfDirsInMemory warns when the temp directory or the spool sits on a
// RAM-backed filesystem (tmpfs): advisory archives, uploads and cold files
// are written there, and on tmpfs they take memory instead of disk.
func warnIfDirsInMemory(spoolDir string) {
	for _, d := range []struct{ setting, path string }{
		{"TMPDIR", os.TempDir()},
		{"spool.dir (KURRA_SPOOL_DIR)", spoolDir},
	} {
		if inMemory, ok := onTmpfs(d.path); ok && inMemory {
			slog.Warn("a working directory is on a RAM-backed tmpfs: the files written there (advisory archives up to ~800 MB, uploads, cold downloads) use memory, not disk. Point "+d.setting+" at a disk-backed directory",
				"setting", d.setting, "path", d.path)
		}
	}
}
