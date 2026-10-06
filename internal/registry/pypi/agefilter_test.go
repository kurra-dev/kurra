package pypi

import (
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/pypiindex"
)

func TestFilterIndex(t *testing.T) {
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	hides := func(_ string, up time.Time) bool { return up.IsZero() || up.After(cutoff) }
	old := "2026-09-01T00:00:00.000000Z"
	fresh := "2026-10-05T00:00:00.000000Z"

	file := func(name, upload string) any {
		f := map[string]any{"filename": name, "url": "https://x/" + name}
		if upload != "" {
			f["upload-time"] = upload
		}
		return f
	}
	names := func(doc map[string]any) []string {
		var out []string
		for _, f := range doc["files"].([]any) {
			out = append(out, f.(map[string]any)["filename"].(string))
		}
		return out
	}

	tests := []struct {
		name         string
		files        []any
		versions     []any
		wantFiles    []string
		wantVersions []any
	}{
		{"fresh hidden, old kept", []any{file("foo-1.0.tar.gz", old), file("foo-2.0.tar.gz", fresh)}, nil, []string{"foo-1.0.tar.gz"}, nil},
		{"version dropped when all files hidden",
			[]any{file("foo-1.0.tar.gz", old), file("foo-2.0-py3-none-any.whl", fresh), file("foo-2.0.tar.gz", fresh)},
			[]any{"1.0", "2.0"}, []string{"foo-1.0.tar.gz"}, []any{"1.0"}},
		{"version kept while a file remains",
			[]any{file("foo-2.0-py3-none-any.whl", old), file("foo-2.0.tar.gz", fresh)},
			[]any{"2.0"}, []string{"foo-2.0-py3-none-any.whl"}, []any{"2.0"}},
		{"no upload-time is unknown and decided by the rule", []any{file("foo-1.0.tar.gz", ""), file("foo-0.9.tar.gz", old)},
			[]any{"0.9", "1.0"}, []string{"foo-0.9.tar.gz"}, []any{"0.9"}},
		{"nothing hidden leaves the document alone", []any{file("foo-1.0.tar.gz", old)}, []any{"1.0", "9.9"}, []string{"foo-1.0.tar.gz"}, []any{"1.0", "9.9"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := map[string]any{"name": "foo", "meta": map[string]any{"api-version": "1.1"}, "files": tc.files}
			if tc.versions != nil {
				doc["versions"] = tc.versions
			}
			FilterIndex(doc, hides)
			if got := names(doc); !reflect.DeepEqual(got, tc.wantFiles) {
				t.Fatalf("files = %v, want %v", got, tc.wantFiles)
			}
			if tc.versions != nil && !reflect.DeepEqual(doc["versions"], tc.wantVersions) {
				t.Fatalf("versions = %v, want %v", doc["versions"], tc.wantVersions)
			}
			if doc["name"] != "foo" {
				t.Fatal("other fields must survive")
			}
		})
	}
}

// An HTML page carries no upload-time: every file is unknown, the rule
// decides, and the result is still a page that renders.
func TestFilterIndex_HTMLOnlyUpstream(t *testing.T) {
	page, _ := url.Parse("https://up.example/simple/foo/")
	body := []byte(`<html><body><a href="https://f.example/foo-1.0.tar.gz#sha256=aa">foo-1.0.tar.gz</a></body></html>`)
	doc, err := pypiindex.Parse("text/html", body, page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	var seen []time.Time
	FilterIndex(doc, func(_ string, up time.Time) bool { seen = append(seen, up); return true })
	if len(seen) != 1 || !seen[0].IsZero() {
		t.Fatalf("hides saw %v, want one zero time", seen)
	}
	if files := doc["files"].([]any); len(files) != 0 {
		t.Fatalf("files = %v, want none", files)
	}
	if out := pypiindex.RenderHTML(doc, "foo"); len(out) == 0 {
		t.Fatal("empty page")
	}
}
