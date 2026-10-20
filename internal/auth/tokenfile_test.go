package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareTokenFile_CreatesFileAndParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "token")
	if err := PrepareTokenFile(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", info.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %v, want 0700", dir.Mode().Perm())
	}
}

func TestPrepareTokenFile_KeepsContentsAndNarrowsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil { //nolint:gosec // exercising a too-wide existing file
		t.Fatal(err)
	}
	if err := PrepareTokenFile(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path) //nolint:gosec // test path
	if err != nil || string(got) != "old" {
		t.Fatalf("contents = %q, %v; want them untouched", got, err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestPrepareTokenFile_Unwritable(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := PrepareTokenFile(filepath.Join(blocker, "token"))
	if err == nil || !strings.Contains(err.Error(), "KURRA_BOOTSTRAP_TOKEN_FILE") {
		t.Fatalf("err = %v, want one naming KURRA_BOOTSTRAP_TOKEN_FILE", err)
	}
}
