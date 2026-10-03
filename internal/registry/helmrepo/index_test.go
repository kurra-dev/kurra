package helmrepo

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gopkg.in/yaml.v3"
)

const sampleIndex = `apiVersion: v1
generated: "2024-01-01T00:00:00Z"
annotations:
  note: kept
entries:
  nginx:
  - name: nginx
    version: 1.2.0
    description: |
      A multi-line

      description.
    urls:
    - charts/nginx-1.2.0.tgz
    digest: 0000000000000000000000000000000000000000000000000000000000000001
    keywords: [web, proxy]
  - name: nginx
    version: 1.1.0
    urls:
    - https://downloads.example.net/nginx-1.1.0.tgz
    - https://mirror.example.net/nginx-1.1.0.tgz
    digest: sha256:0000000000000000000000000000000000000000000000000000000000000002
  redis:
  - name: redis
    version: 7.0.0+build.5
    urls:
    - /root/redis-7.0.0.tgz
`

func parseSample(t *testing.T) *Index {
	t.Helper()
	ix, err := Parse([]byte(sampleIndex), "https://charts.example.com/stable")
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestParse_RewritesURLsAndResolvesSources(t *testing.T) {
	ix := parseSample(t)

	if got := strings.Join(ix.Names(), ","); got != "nginx,redis" {
		t.Fatalf("names = %s", got)
	}
	for _, tc := range []struct{ name, version, url, digest string }{
		// Relative to the repository, as Helm resolves it under a prefixed URL.
		{"nginx", "1.2.0", "https://charts.example.com/stable/charts/nginx-1.2.0.tgz", strings.Repeat("0", 63) + "1"},
		// Only the first URL counts; a sha256: prefix is dropped.
		{"nginx", "1.1.0", "https://downloads.example.net/nginx-1.1.0.tgz", strings.Repeat("0", 63) + "2"},
		// Root-relative resolves against the host root; no digest.
		{"redis", "7.0.0+build.5", "https://charts.example.com/root/redis-7.0.0.tgz", ""},
	} {
		e, ok := ix.Lookup(tc.name, tc.version)
		if !ok || e.Source.URL != tc.url || e.Source.Digest != tc.digest {
			t.Errorf("%s %s = %+v (found %v), want %s digest %q", tc.name, tc.version, e, ok, tc.url, tc.digest)
		}
	}

	out := string(ix.Render(nil, nil))
	if strings.Contains(out, "downloads.example.net") || strings.Contains(out, "mirror.example.net") || strings.Contains(out, "/root/redis") {
		t.Fatalf("an upstream URL survived the rewrite:\n%s", out)
	}
	var doc struct {
		APIVersion  string            `yaml:"apiVersion"`
		Annotations map[string]string `yaml:"annotations"`
		Entries     map[string][]struct {
			Name, Version, Description, Digest string
			URLs                               []string `yaml:"urls"`
		}
	}
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("rendered index is not YAML: %v\n%s", err, out)
	}
	if doc.APIVersion != "v1" || doc.Annotations["note"] != "kept" || len(doc.Entries["nginx"]) != 2 || len(doc.Entries["redis"]) != 1 {
		t.Fatalf("rendered document = %+v", doc)
	}
	first := doc.Entries["nginx"][0]
	if first.Version != "1.2.0" || len(first.URLs) != 1 || first.URLs[0] != "charts/nginx/nginx-1.2.0.tgz" {
		t.Fatalf("first nginx entry = %+v", first)
	}
	if first.Description != "A multi-line\n\ndescription.\n" {
		t.Fatalf("a multi-line description changed: %q", first.Description)
	}
	if redis := doc.Entries["redis"][0]; redis.Digest != "" || redis.URLs[0] != "charts/redis/redis-7.0.0+build.5.tgz" {
		t.Fatalf("redis entry = %+v: a digest must not be invented", redis)
	}
}

// What kurra serves is read back by Helm, so the rendered document must parse
// again to the same set of entries.
func TestRender_RoundTrips(t *testing.T) {
	ix := parseSample(t)
	again, err := Parse(ix.Render(nil, nil), "https://kurra.example.com/helm/mirror")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range ix.Names() {
		for _, e := range ix.Entries(name) {
			got, ok := again.Lookup(e.Name, e.Version)
			if !ok || got.Source.Digest != e.Source.Digest {
				t.Errorf("%s %s lost in the round trip", e.Name, e.Version)
			}
		}
	}
	if !strings.HasPrefix(string(ix.Render(nil, nil)), "annotations:") && !strings.Contains(string(ix.Render(nil, nil)), "entries:") {
		t.Fatal("rendered index has no entries")
	}
}

func TestParse_DropsWhatCannotBeServed(t *testing.T) {
	body := `apiVersion: v1
entries:
  good:
  - {name: good, version: 1.0.0, urls: [good-1.0.0.tgz]}
  - {name: good, version: 1.0.0, urls: [other.tgz]}
  - {name: good, version: "../1", urls: [a.tgz]}
  - {name: good, version: 2.0.0, urls: []}
  - {name: good, version: 3.0.0}
  - {name: good, version: 4.0.0, urls: ["file:///etc/passwd"]}
  - {name: good, version: 5.0.0, urls: ["https://user:pw@host.example/x.tgz"]}
  - {name: other, version: 6.0.0, urls: [x.tgz]}
  "../evil":
  - {name: "../evil", version: 1.0.0, urls: [x.tgz]}
  not-a-list: {name: not-a-list, version: 1.0.0}
`
	ix, err := Parse([]byte(body), "https://charts.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(ix.Entries("good")); got != 1 {
		t.Fatalf("%d entries of good, want only the first", got)
	}
	if e, _ := ix.Lookup("good", "1.0.0"); e.Source.URL != "https://charts.example.com/good-1.0.0.tgz" {
		t.Fatalf("duplicate resolved to %s, want the first one kept", e.Source.URL)
	}
	if len(ix.Names()) != 1 {
		t.Fatalf("names = %v", ix.Names())
	}
}

func TestParse_RefusesDocumentsThatAreNotIndexes(t *testing.T) {
	for name, body := range map[string]string{
		"html":        "<html><body>login</body></html>",
		"empty":       "",
		"scalar":      "just text",
		"list":        "- a\n- b\n",
		"anchors":     "apiVersion: v1\nx: &a [1,2]\ny: *a\nentries: {}\n",
		"entries":     "apiVersion: v1\nentries: [a]\n",
		"broken yaml": "entries: {a: [",
	} {
		if _, err := Parse([]byte(body), "https://charts.example.com"); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, body := range map[string]string{
		"no entries":    "apiVersion: v1\n",
		"null entries":  "apiVersion: v1\nentries:\n",
		"empty entries": "apiVersion: v1\nentries: {}\n",
	} {
		ix, err := Parse([]byte(body), "https://charts.example.com")
		if err != nil || len(ix.Names()) != 0 {
			t.Errorf("%s: %v", name, err)
		}
		if out := string(ix.Render(nil, nil)); !strings.Contains(out, "entries: {}") {
			t.Errorf("%s: rendered %q", name, out)
		}
	}
}

func TestRender_DropsDeniedAndAddsExtras(t *testing.T) {
	ix := parseSample(t)
	denied := func(name string) bool { return name == "redis" }
	out := string(ix.Render(denied, nil))
	if strings.Contains(out, "redis") || !strings.Contains(out, "nginx") {
		t.Fatalf("denied chart still listed or the rest lost:\n%s", out)
	}

	frag := []byte("name: nginx\nversion: 0.9.0\nurls:\n  - charts/nginx/nginx-0.9.0.tgz")
	extras := []Extra{
		{Name: "nginx", Version: "0.9.0", Fragment: frag},
		// Still listed upstream, so not added a second time.
		{Name: "nginx", Version: "1.2.0", Fragment: []byte("name: nginx\nversion: 1.2.0\nurls: [x]")},
		// Denied names are not added back.
		{Name: "redis", Version: "6.0.0", Fragment: []byte("name: redis\nversion: 6.0.0\nurls: [x]")},
		{Name: "gone", Version: "1.0.0", Fragment: []byte("name: gone\nversion: 1.0.0\nurls: [charts/gone/gone-1.0.0.tgz]")},
		{Name: "../bad", Version: "1.0.0", Fragment: frag},
	}
	out = string(ix.Render(denied, extras))
	again, err := Parse([]byte(out), "https://kurra.example.com/helm/m")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range [][2]string{{"nginx", "1.2.0"}, {"nginx", "1.1.0"}, {"nginx", "0.9.0"}, {"gone", "1.0.0"}} {
		if _, ok := again.Lookup(want[0], want[1]); !ok {
			t.Errorf("%v missing:\n%s", want, out)
		}
	}
	if _, ok := again.Lookup("redis", "6.0.0"); ok || strings.Contains(out, "redis") {
		t.Errorf("a denied extra was added:\n%s", out)
	}
	if n := len(again.Entries("nginx")); n != 3 {
		t.Errorf("%d nginx entries, want 3:\n%s", n, out)
	}
}

func TestRender_IsKeptPerDeniedSetAndExtras(t *testing.T) {
	ix := parseSample(t)
	a := ix.Render(nil, nil)
	b := ix.Render(nil, nil)
	if &a[0] != &b[0] {
		t.Fatal("an unchanged render was built again")
	}
	deny := func(name string) bool { return name == "redis" }
	c := ix.Render(deny, nil)
	if string(c) == string(a) {
		t.Fatal("a different denied set rendered the same document")
	}
	if d := ix.Render(deny, nil); &c[0] != &d[0] {
		t.Fatal("the denied variant was built again")
	}
}

func TestIndexCache_ParsesOnceAndBoundsBytes(t *testing.T) {
	cache := NewIndexCache(1 << 20)
	var builds atomic.Int64
	build := func() (*Index, error) {
		builds.Add(1)
		return Parse([]byte(sampleIndex), "https://charts.example.com")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := cache.Get("k", build); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := cache.Get("k", build); err != nil || builds.Load() != 1 {
		t.Fatalf("%d builds for one key, err %v", builds.Load(), err)
	}

	// A failed build is not remembered.
	if _, err := cache.Get("bad", func() (*Index, error) { return Parse([]byte("nope"), "https://x.example") }); err == nil {
		t.Fatal("a bad index was accepted")
	}
	if cache.Len() != 1 {
		t.Fatalf("%d cached entries after a failed build", cache.Len())
	}

	// A tight bound keeps only the newest.
	small := NewIndexCache(1)
	for _, k := range []string{"a", "b", "c"} {
		if _, err := small.Get(k, build); err != nil {
			t.Fatal(err)
		}
	}
	if small.Len() != 1 {
		t.Fatalf("%d entries kept under a 1 byte bound, want 1", small.Len())
	}
}

func bigIndex(charts, versions int) []byte {
	var b strings.Builder
	b.WriteString("apiVersion: v1\nentries:\n")
	for c := range charts {
		fmt.Fprintf(&b, "  chart-%d:\n", c)
		for v := range versions {
			fmt.Fprintf(&b, "  - annotations:\n      category: Infrastructure\n    apiVersion: v2\n    appVersion: %d.%d.0\n    created: \"2024-01-01T00:00:00Z\"\n"+
				"    description: A packaged application %d with a description that is about as long as the real ones are\n"+
				"    digest: %064x\n    home: https://example.com/charts\n    icon: https://example.com/icon.png\n    keywords: [a, b, c]\n"+
				"    maintainers:\n    - name: Maintainers\n      url: https://example.com\n    name: chart-%d\n    sources:\n    - https://example.com/src\n"+
				"    urls:\n    - https://charts.example.com/charts/chart-%d-%d.%d.%d.tgz\n    version: %d.%d.%d\n",
				c, v, c, c*1000+v, c, c, v, 0, 0, v, 0, 0)
		}
	}
	return []byte(b.String())
}

// BenchmarkParse15kEntries parses an index of the size of a large public
// repository and reports the memory a parse costs.
func BenchmarkParse15kEntries(b *testing.B) {
	body := bigIndex(300, 50)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(body, "https://charts.example.com"); err != nil {
			b.Fatal(err)
		}
	}
}

// A parse of 15,000 entries must stay within a bounded multiple of the index's
// size in allocations (about 80 times today), or a few concurrent updates could
// exhaust a replica.
func TestParse_AllocationCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("allocation measurement")
	}
	body := bigIndex(300, 50)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	ix, err := Parse(body, "https://charts.example.com")
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if len(ix.Names()) != 300 {
		t.Fatalf("%d charts parsed", len(ix.Names()))
	}
	allocated := after.TotalAlloc - before.TotalAlloc
	ceiling := uint64(len(body)) * 100
	t.Logf("index %d bytes, parse allocated %d bytes (%.1fx), held %d", len(body), allocated, float64(allocated)/float64(len(body)), ix.Size())
	if allocated > ceiling {
		t.Fatalf("parse allocated %d bytes for a %d byte index, ceiling %d", allocated, len(body), ceiling)
	}
}
