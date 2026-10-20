package pypiindex

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/fileversion"
)

func TestNegotiate(t *testing.T) {
	for _, tc := range []struct {
		accept string
		want   string
		ok     bool
	}{
		{"", FormatJSON.ContentType, true},
		{"*/*", FormatJSON.ContentType, true},
		{"application/vnd.pypi.simple.v1+json", FormatJSON.ContentType, true},
		{"application/vnd.pypi.simple.latest+json", FormatJSON.ContentType, true},
		{"application/vnd.pypi.simple.v1+html", FormatHTMLv1.ContentType, true},
		{"text/html", FormatHTML.ContentType, true},
		// pip's header: JSON first, HTML as fallbacks.
		{"application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html; q=0.1, text/html; q=0.01", FormatJSON.ContentType, true},
		// An HTML-only client.
		{"text/html, */*;q=0.1", FormatHTML.ContentType, true},
		{"application/vnd.pypi.simple.v1+json;q=0.2, text/html;q=0.9", FormatHTML.ContentType, true},
		{"application/vnd.pypi.simple.v1+json;q=0, text/html", FormatHTML.ContentType, true},
		{"text/*", FormatHTML.ContentType, true},
		{"application/json", "", false},
		{"text/plain", "", false},
		{"application/vnd.pypi.simple.v1+json;q=0", "", false},
	} {
		t.Run(tc.accept, func(t *testing.T) {
			got, ok := Negotiate(tc.accept)
			if ok != tc.ok || (ok && got.ContentType != tc.want) {
				t.Fatalf("Negotiate(%q) = %q, %v, want %q, %v", tc.accept, got.ContentType, ok, tc.want, tc.ok)
			}
		})
	}
}

const htmlPage = `<!DOCTYPE html>
<html><head><base href="https://cdn.example/base/"><meta name="pypi:repository-version" content="1.0"></head>
<body>
<a href="https://files.example/p/foo-1.0-py3-none-any.whl#sha256=abc123" data-requires-python="&gt;=3.8" data-core-metadata="sha256=def456" data-gpg-sig="true">foo-1.0-py3-none-any.whl</a><br/>
<a href="foo-0.9.tar.gz#sha256=aaa" data-yanked="broken release">foo-0.9.tar.gz</a><br/>
<a href="foo-0.8.tar.gz" data-yanked="">foo-0.8.tar.gz</a><br/>
<a data-dist-info-metadata="true" href="foo-0.7.tar.gz#md5=bbb">foo-0.7.tar.gz</a>
<a>no link</a>
</body></html>`

func TestParseHTML(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	doc, err := Parse("text/html; charset=utf-8", []byte(htmlPage), page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	files := Files(doc)
	if len(files) != 4 {
		t.Fatalf("got %d files, want 4 (an anchor without href is dropped): %v", len(files), files)
	}

	whl := files[0]
	if whl["filename"] != "foo-1.0-py3-none-any.whl" || whl["url"] != "https://files.example/p/foo-1.0-py3-none-any.whl" {
		t.Fatalf("wheel = %v", whl)
	}
	if !reflect.DeepEqual(whl["hashes"], map[string]any{"sha256": "abc123"}) {
		t.Fatalf("hashes = %v", whl["hashes"])
	}
	if whl["requires-python"] != ">=3.8" {
		t.Fatalf("requires-python = %v", whl["requires-python"])
	}
	if !reflect.DeepEqual(whl["core-metadata"], map[string]any{"sha256": "def456"}) {
		t.Fatalf("core-metadata = %v", whl["core-metadata"])
	}
	if whl["gpg-sig"] != true {
		t.Fatalf("gpg-sig = %v", whl["gpg-sig"])
	}

	// Relative hrefs resolve against <base>.
	if files[1]["url"] != "https://cdn.example/base/foo-0.9.tar.gz" {
		t.Fatalf("relative url = %v", files[1]["url"])
	}
	if files[1]["yanked"] != "broken release" || files[2]["yanked"] != true {
		t.Fatalf("yanked = %v, %v", files[1]["yanked"], files[2]["yanked"])
	}
	if _, has := files[2]["hashes"].(map[string]any)["sha256"]; has || len(files[2]["hashes"].(map[string]any)) != 0 {
		t.Fatalf("a link without a fragment has no hashes: %v", files[2]["hashes"])
	}
	if files[3]["core-metadata"] != true || !reflect.DeepEqual(files[3]["hashes"], map[string]any{"md5": "bbb"}) {
		t.Fatalf("legacy metadata attribute = %v, hashes = %v", files[3]["core-metadata"], files[3]["hashes"])
	}
}

func TestParseHTML_RelativeToPage(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	doc, err := Parse("text/html", []byte(`<a href="../../packages/foo-1.0.tar.gz#sha256=aa">foo-1.0.tar.gz</a>`), page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	if got := Files(doc)[0]["url"]; got != "https://index.example/packages/foo-1.0.tar.gz" {
		t.Fatalf("url = %v", got)
	}
}

func TestParse_SniffsTypeWhenMissing(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	if _, err := Parse("", []byte(`{"files":[]}`), page, "foo"); err != nil {
		t.Fatalf("JSON without a content type: %v", err)
	}
	if _, err := Parse("application/octet-stream", []byte(`<a href="x.whl">x.whl</a>`), page, "foo"); err != nil {
		t.Fatalf("HTML without a content type: %v", err)
	}
}

func TestParseJSON_Malformed(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	for _, body := range []string{`{`, `[]`, `null`, `{"files":{}}`, `{"files":[1]}`} {
		if _, err := Parse("application/vnd.pypi.simple.v1+json", []byte(body), page, "foo"); err == nil {
			t.Fatalf("Parse(%s) succeeded", body)
		}
	}
}

func TestRewriteFiles(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	doc, err := Parse("application/vnd.pypi.simple.v1+json", []byte(`{
		"meta": {"api-version": "1.4", "tracks": ["x"]},
		"name": "foo",
		"project-status": {"status": "active"},
		"alternate-locations": ["https://elsewhere/simple/foo/"],
		"files": [
			{"filename": "a.whl", "url": "https://files.example/a.whl", "hashes": {"sha256": "aa"}, "provenance": "https://pypi.example/integrity/a"},
			{"filename": "b.tar.gz", "url": "../../b.tar.gz", "hashes": {}},
			{"filename": "c.tar.gz", "url": "ftp://files.example/c.tar.gz", "hashes": {}},
			{"filename": "d.tar.gz", "url": "%zz", "hashes": {}}
		]}`), page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	RewriteFiles(doc, page, func(abs *url.URL) (string, bool) {
		if abs.Scheme != "https" {
			return "", false
		}
		return "https://kurra/files/" + abs.Host + abs.Path, true
	})

	files := Files(doc)
	if len(files) != 2 {
		t.Fatalf("files = %v, want the two https ones", files)
	}
	if files[0]["url"] != "https://kurra/files/files.example/a.whl" || files[1]["url"] != "https://kurra/files/index.example/b.tar.gz" {
		t.Fatalf("urls = %v, %v", files[0]["url"], files[1]["url"])
	}
	if _, has := files[0]["provenance"]; has {
		t.Fatal("provenance still points at the upstream")
	}
	if _, has := doc["alternate-locations"]; has {
		t.Fatal("alternate-locations kept")
	}
	if _, has := doc["meta"].(map[string]any)["tracks"]; has {
		t.Fatal("tracks kept")
	}
	if doc["project-status"] == nil {
		t.Fatal("project-status dropped")
	}
	out, err := Marshal(doc)
	if err != nil || !strings.Contains(string(out), `"api-version":"1.4"`) {
		t.Fatalf("Marshal = %s, %v", out, err)
	}
}

func TestFileOrigins(t *testing.T) {
	page, _ := url.Parse("http://127.0.0.1:9/simple/foo/")
	doc := map[string]any{"files": []any{
		map[string]any{"url": "https://Files.Example/a.whl"},
		map[string]any{"url": "../../b.whl"},
		map[string]any{"url": "javascript:alert(1)"},
	}}
	got := FileOrigins(doc, page)
	want := map[string]bool{"https://files.example": true, "http://127.0.0.1:9": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("origins = %v, want %v", got, want)
	}
}

// A JSON page rendered as HTML and read back keeps what installers act on.
func TestRenderHTML_RoundTrip(t *testing.T) {
	page, _ := url.Parse("https://index.example/simple/foo/")
	doc, err := Parse("application/vnd.pypi.simple.v1+json", []byte(`{"name":"Foo","files":[
		{"filename":"foo-1.0-py3-none-any.whl","url":"https://kurra/files/foo-1.0-py3-none-any.whl","hashes":{"sha256":"abc","md5":"zzz"},
		 "requires-python":">=3.8,<4","core-metadata":{"sha256":"def"},"yanked":"bad <release> & more","gpg-sig":false},
		{"filename":"foo-1.1.tar.gz","url":"https://kurra/files/foo-1.1.tar.gz","hashes":{"sha256":"123"},"yanked":true,"core-metadata":true},
		{"filename":"foo-1.2.tar.gz","url":"https://kurra/files/foo-1.2.tar.gz","hashes":{"sha256":"456"},"yanked":false}
	]}`), page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	rendered := RenderHTML(doc, "foo")
	text := string(rendered)
	for _, want := range []string{
		`<h1>Links for Foo</h1>`,
		`href="https://kurra/files/foo-1.0-py3-none-any.whl#sha256=abc"`,
		`data-requires-python="&gt;=3.8,&lt;4"`,
		`data-core-metadata="sha256=def" data-dist-info-metadata="sha256=def"`,
		`data-yanked="bad &lt;release&gt; &amp; more"`,
		`data-gpg-sig="false"`,
		`data-core-metadata="true"`,
		`data-yanked=""`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("page lacks %s:\n%s", want, text)
		}
	}
	if strings.Count(text, "data-yanked") != 2 {
		t.Fatalf("a file with yanked:false must not be marked yanked:\n%s", text)
	}

	back, err := Parse("text/html", rendered, page, "foo")
	if err != nil {
		t.Fatal(err)
	}
	files := Files(back)
	if len(files) != 3 {
		t.Fatalf("round trip lost files: %v", files)
	}
	if files[0]["yanked"] != "bad <release> & more" || files[0]["requires-python"] != ">=3.8,<4" {
		t.Fatalf("round trip = %v", files[0])
	}
	if files[1]["yanked"] != true || files[1]["core-metadata"] != true {
		t.Fatalf("round trip = %v", files[1])
	}
	if _, has := files[2]["yanked"]; has {
		t.Fatalf("round trip yanked an unyanked file: %v", files[2])
	}
	if !reflect.DeepEqual(files[0]["core-metadata"], map[string]any{"sha256": "def"}) {
		t.Fatalf("core-metadata = %v", files[0]["core-metadata"])
	}

	// The JSON form stays valid JSON.
	out, err := Marshal(back)
	if err != nil || !json.Valid(out) {
		t.Fatalf("Marshal: %v", err)
	}
}

func TestFilenameProjects(t *testing.T) {
	for _, tc := range []struct {
		filename string
		want     []string
	}{
		{"requests-2.31.0-py3-none-any.whl", []string{"requests"}},
		{"requests-2.31.0-1-py3-none-any.whl", []string{"requests"}},
		{"My_Pkg.Name-1.0-py3-none-any.whl", []string{"my-pkg-name"}},
		{"requests-2.31.0-py3-none-any.whl.metadata", []string{"requests"}},
		{"requests-2.31.0.tar.gz", []string{"requests"}},
		{"requests-2.31.0.tar.gz.asc", []string{"requests"}},
		{"Foo_Bar-1.0.zip", []string{"foo-bar"}},
		{"foo-bar-1.0.tgz", []string{"foo-bar"}},
		// A dash followed by a digit is a version start or part of the name:
		// both are candidates.
		{"django-2fa-1.0.tar.gz", []string{"django", "django-2fa"}},
		{"foo-1.0-1.tar.gz", []string{"foo", "foo-1-0"}},
		{"foo-v1.0.tar.gz", []string{"foo"}},
		{"pkg-1.0-py3.8.egg", []string{"pkg"}},
	} {
		got, ok := FilenameProjects(tc.filename)
		if !ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("FilenameProjects(%q) = %v, %v, want %v", tc.filename, got, ok, tc.want)
		}
	}

	for _, bad := range []string{
		"", "requests", "requests.tar.gz", "-1.0.tar.gz", "foo-bar.tar.gz",
		"x-1.0-py3-none.whl", "a/b-1.0.tar.gz", "foo-1.0.txt", "..", "foo-1.0.tar.gz.metadata.metadata",
		"foo-1.0.exe", "foo-1.0.msi", "foo-1.0.rpm", "foo-1.0.win-amd64-py3.8.exe",
	} {
		if got, ok := FilenameProjects(bad); ok {
			t.Errorf("FilenameProjects(%q) = %v, want not a distribution", bad, got)
		}
	}
}

// A file name is routable only when its version can be read, whichever
// project it is read as.
func TestFilenameProjects_EveryReadingHasAVersion(t *testing.T) {
	for _, ext := range []string{".whl", ".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".zip", ".egg", ".exe", ".msi", ".rpm"} {
		for _, suffix := range []string{"", ".metadata", ".asc"} {
			file := "django-2fa-1.0-py3-none-any" + ext + suffix
			if ext != ".whl" {
				file = "django-2fa-1.0" + ext + suffix
			}
			projects, ok := FilenameProjects(file)
			if !ok {
				continue
			}
			for _, project := range projects {
				if _, ok := fileversion.PyPI(project, file); !ok {
					t.Errorf("%q is routable as %q but has no readable version", file, project)
				}
			}
		}
	}
}
