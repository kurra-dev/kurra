package gomodhosted_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The real go command reads the retract and Deprecated directives from the
// go.mod that kurra serves unchanged: a retracted version is hidden from the
// version list unless asked for, @latest does not select it, a pinned retracted
// version still downloads, and the deprecation message comes through. The
// commit time the uploader recorded is the Time go reports.
func TestGoClient_RetractionDeprecationAndTime(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		base, host, cert := tlsServer(t, e.router())
		router := e.router()

		const mod = "example.com/acme/foo"
		rec := e.uploadFields(t, router, "kurra_test", mod, "v1.0.0", buildModuleZipWith(t, mod, "v1.0.0", "1.21", fooSource), map[string]string{"time": "2024-03-04T05:06:07Z"})
		requireStatus(t, rec, http.StatusCreated)
		goMod := "// Deprecated: use example.com/acme/bar instead.\nmodule " + mod + "\n\ngo 1.21\n\nretract v1.0.0 // broken\n"
		e.mustUpload(t, router, mod, "v1.1.0", buildModuleZipFiles(t, mod, "v1.1.0", map[string]string{"go.mod": goMod, "foo.go": fooSource}))

		g := newGoRun(t, base+"/go/"+hostedSlug, host, cert, "kurra_test")
		consumer := newConsumer(t, mod)

		if got := g.must(consumer, "list", "-m", "-versions", mod); strings.TrimSpace(got) != mod+" v1.1.0" {
			t.Fatalf("go list -m -versions = %q, want the retracted version hidden", got)
		}
		if got := g.must(consumer, "list", "-m", "-retracted", "-versions", mod); strings.TrimSpace(got) != mod+" v1.0.0 v1.1.0" {
			t.Fatalf("go list -m -retracted -versions = %q, want both", got)
		}

		out := g.must(consumer, "list", "-m", "-u", "-json", mod+"@latest")
		var latest struct {
			Version    string
			Deprecated string
		}
		if err := json.Unmarshal([]byte(out), &latest); err != nil || latest.Version != "v1.1.0" || !strings.Contains(latest.Deprecated, "use example.com/acme/bar") {
			t.Fatalf("go list -m -json %s@latest = %s", mod, out)
		}

		out = g.must(consumer, "list", "-m", "-json", mod+"@v1.0.0")
		var pinned struct {
			Version string
			Time    string
		}
		if err := json.Unmarshal([]byte(out), &pinned); err != nil || pinned.Version != "v1.0.0" || pinned.Time != "2024-03-04T05:06:07Z" {
			t.Fatalf("go list -m -json %s@v1.0.0 = %s, want the recorded commit time", mod, out)
		}
		// A retracted version still downloads for the build that pins it.
		g.must(consumer, "get", mod+"@v1.0.0")
		g.must(consumer, "mod", "verify")
		g.must(consumer, "build", "./...")
	})
}
