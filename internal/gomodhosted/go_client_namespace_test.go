package gomodhosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// The real go command against the tenant's mirror once the tenant hosts a
// path: the mirror's refusal is a 403 that does not fall through to the next
// proxy of a comma-separated GOPROXY, so the go command stops and prints the
// reason, while the hosted registry listed on its own serves the module. What
// each prints is what the documentation quotes. Go has no publish protocol, so
// the upload-side refusals (strict mode, a public path) are the admin API's
// JSON errors, checked in the other tests.
func TestGoClient_MirrorRefusesAHostedPath(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	base, host, cert := tlsServer(t, router)

	const mod = "example.com/pub/foo"
	e.upstream.setPublic(mod)
	consumer := newConsumer(t, mod)
	mirror := newGoRun(t, base+"/go/"+mirrorSlug, host, cert, "kurra_test")

	// Before the upload the mirror lists the public module.
	if got := mirror.must(consumer, "list", "-m", "-versions", mod); strings.TrimSpace(got) != mod+" v1.0.0" {
		t.Fatalf("mirror before the upload: go list -m -versions = %q", got)
	}

	// The tenant's administrator accepts the shadowing and uploads the path.
	if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "go", "name": mod}); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	e.mustUpload(t, router, mod, "v1.0.0", buildModuleZipWith(t, mod, "v1.0.0", "1.21", fooSource))

	out, err := mirror.cmd(consumer, "list", "-m", "-versions", mod)
	t.Logf("go list -m -versions through the mirror (err=%v):\n%s", err, out)
	if err == nil || !strings.Contains(out, "403") || !strings.Contains(out, "reserved by a hosted registry") {
		t.Fatalf("mirror after the upload: err = %v, output %q; want the 403 and its reason", err, out)
	}
	out, err = mirror.cmd(consumer, "get", mod+"@v1.0.0")
	t.Logf("go get through the mirror (err=%v):\n%s", err, out)
	if err == nil || !strings.Contains(out, "403") {
		t.Fatalf("go get through the mirror: err = %v, output %q; want a 403", err, out)
	}

	// A comma does not rescue it: only 404 and 410 move on to the next proxy,
	// and the hosted registry listed second is never asked for the reason.
	both := newGoRun(t, base+"/go/"+mirrorSlug+","+base+"/go/"+hostedSlug, host, cert, "kurra_test")
	out, err = both.cmd(consumer, "list", "-m", "-versions", mod)
	t.Logf("go list -m -versions with GOPROXY=mirror,hosted (err=%v):\n%s", err, out)
	if err == nil || !strings.Contains(out, "403") {
		t.Fatalf("mirror first: err = %v, output %q; want a 403 that stops the list", err, out)
	}

	// The hosted registry first serves the module, and the mirror is not asked.
	hits := e.upstream.hitsFor("/" + mod + "/@v/list")
	hostedFirst := newGoRun(t, base+"/go/"+hostedSlug+","+base+"/go/"+mirrorSlug, host, cert, "kurra_test")
	if got := hostedFirst.must(consumer, "list", "-m", "-versions", mod); strings.TrimSpace(got) != mod+" v1.0.0" {
		t.Fatalf("hosted first: go list -m -versions = %q", got)
	}
	hostedFirst.must(consumer, "get", mod+"@v1.0.0")
	hostedFirst.must(consumer, "build", "./...")
	if e.upstream.hitsFor("/"+mod+"/@v/list") != hits {
		t.Fatal("the mirror's upstream was asked for a path the tenant hosts")
	}

	// A public module the tenant does not host is unaffected.
	other := newConsumer(t, "example.com/mirrored")
	if got := mirror.must(other, "list", "-m", "-versions", "example.com/mirrored"); strings.TrimSpace(got) != "example.com/mirrored v1.0.0" {
		t.Fatalf("unrelated module: go list -m -versions = %q", got)
	}
}
