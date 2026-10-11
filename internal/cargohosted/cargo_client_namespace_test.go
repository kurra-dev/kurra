package cargohosted_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The real cargo client against a hosted registry in strict mode, a public
// name, a dependency on a name the mirrors refuse, and the mirror's denial of a
// name the tenant hosts: what each prints is what the documentation quotes.
func TestRealCargo_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	base := startServer(t, e)
	router := e.router()
	run := newCargoRun(t, base+"/cargo/"+hostedSlug, "kurra_test")
	work := t.TempDir()

	crate := func(dir, name, deps string) string {
		d := filepath.Join(work, dir)
		writeFiles(t, d, map[string]string{
			"Cargo.toml": "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\ndescription = \"d\"\nlicense = \"MIT\"\n" + deps,
			"src/lib.rs": "pub fn f() -> u32 { 1 }\n",
		})
		return d
	}
	publishArgs := []string{"publish", "--registry", "kurra", "--allow-dirty", "--no-verify"}

	// Strict mode: the name is not reserved.
	demo := crate("demo", "kurra-ns-demo", "")
	e.setStrict(t, e.hosted, true)
	out, err := run.cmd(demo, publishArgs...)
	t.Logf("cargo publish, strict mode, unreserved name:\n%s", out)
	if err == nil || !strings.Contains(out, "403 Forbidden") || !strings.Contains(out, "no reservation of this registry covers the crate") || !strings.Contains(out, "strict mode") {
		t.Fatalf("cargo against strict mode: err = %v\n%s", err, out)
	}
	e.setStrict(t, e.hosted, false)

	// The guardrail: the name is public on the tenant's mirror.
	e.upstream.setPublic("kurra-ns-demo")
	out, err = run.cmd(demo, publishArgs...)
	t.Logf("cargo publish, public name:\n%s", out)
	if err == nil || !strings.Contains(out, "409 Conflict") || !strings.Contains(out, "already public") || !strings.Contains(out, "shadow_public_override") {
		t.Fatalf("cargo against the guardrail: err = %v\n%s", err, out)
	}
	if hasCrate(t, e, e.hosted, "kurra-ns-demo") || everHostedHas(t, e, "kurra-ns-demo") {
		t.Fatal("a refused cargo publish left a crate or a record")
	}

	// An administrator accepts the shadowing; the publish goes through.
	if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "cargo", "name": "kurra-ns-demo"}); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	run.must(demo, publishArgs...)

	// The tenant's mirror now refuses the name, whatever the upstream has.
	mirror := newCargoRun(t, base+"/cargo/"+e.namespace.mirror.Slug, "kurra_test")
	consumer := crate("consumer", "consumer", "\n[dependencies]\nkurra-ns-demo = { version = \"0.1\", registry = \"kurra\" }\n")
	out, err = mirror.cmd(consumer, "fetch")
	t.Logf("cargo fetch through the mirror (err=%v):\n%s", err, out)
	if err == nil || !strings.Contains(out, "403") {
		t.Fatalf("cargo fetch of a denied name: err = %v\n%s", err, out)
	}

	// The hosted registry itself still serves it.
	hostedConsumer := crate("hosted-consumer", "hosted-consumer", "\n[dependencies]\nkurra-ns-demo = { version = \"0.1\", registry = \"kurra\" }\n")
	run.must(hostedConsumer, "fetch")
}
