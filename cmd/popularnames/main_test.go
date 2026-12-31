package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Pinned names lead the snapshot whatever their rank, are not repeated where the
// source ranks them, and count toward the size the snapshot is cut to.
func TestWriteSnapshot_PinnedNamesComeFirst(t *testing.T) {
	dir := t.TempDir()
	pins := "# hand-picked\n\nFamous\n  Other-Famous  \n"
	if err := os.WriteFile(filepath.Join(dir, "npm_pinned.txt"), []byte(pins), 0o644); err != nil {
		t.Fatal(err)
	}
	src := source{
		Description: "a stub",
		List: func(context.Context, *client, int, int) ([]ranked, error) {
			return []ranked{{Name: "a"}, {Name: "b"}, {Name: "famous"}, {Name: "c"}}, nil
		},
	}
	if err := writeSnapshot(context.Background(), "npm", src, 4, dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "npm_top.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var names, comments []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(line, "#") {
			comments = append(comments, line)
		} else {
			names = append(names, line)
		}
	}
	if got, want := strings.Join(names, ","), "Famous,Other-Famous,a,b"; got != want {
		t.Errorf("names = %s, want %s", got, want)
	}
	if !strings.Contains(strings.Join(comments, "\n"), "2 names in npm_pinned.txt come first") {
		t.Errorf("the header does not say the names were pinned:\n%s", strings.Join(comments, "\n"))
	}
}

func TestPinned_AMissingFilePinsNothing(t *testing.T) {
	if got := pinned(t.TempDir(), "cargo"); len(got) != 0 {
		t.Errorf("pinned = %v, want none", got)
	}
}
