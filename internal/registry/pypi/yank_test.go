package pypi

import (
	"testing"
	"time"
)

func TestMarkYanked(t *testing.T) {
	doc := map[string]any{"files": []any{
		map[string]any{"filename": "pkg-1.0-py3-none-any.whl", "upload-time": "2026-10-10T00:00:00.123456Z"},
		map[string]any{"filename": "pkg-1.0.tar.gz", "yanked": "broken upstream"},
		map[string]any{"filename": "pkg-2.0.tar.gz", "yanked": true},
	}}
	var uploads = map[string]time.Time{}
	MarkYanked(doc, func(name string, at time.Time) string {
		uploads[name] = at
		if name == "pkg-1.0.tar.gz" || name == "pkg-1.0-py3-none-any.whl" {
			return "blocked by kurra policy"
		}
		return ""
	})
	files := doc["files"].([]any)
	if got := files[0].(map[string]any)["yanked"]; got != "blocked by kurra policy" {
		t.Fatalf("wheel yanked = %v", got)
	}
	if got := files[1].(map[string]any)["yanked"]; got != "blocked by kurra policy" {
		t.Fatalf("our reason replaces the upstream's, got %v", got)
	}
	if got := files[2].(map[string]any)["yanked"]; got != true {
		t.Fatalf("an unrefused file keeps its own yank, got %v", got)
	}
	if uploads["pkg-1.0-py3-none-any.whl"].IsZero() || !uploads["pkg-1.0.tar.gz"].IsZero() {
		t.Fatalf("upload times = %v: stated ones are parsed, absent ones are zero", uploads)
	}
	MarkYanked(map[string]any{}, func(string, time.Time) string { return "x" }) // no files: nothing to do
}
