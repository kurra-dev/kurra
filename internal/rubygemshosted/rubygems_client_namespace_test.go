package rubygemshosted_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The real gem and bundler clients against a hosted registry in strict mode, a
// public name, and the mirror's denial of a name the tenant hosts: what each
// prints is what the documentation quotes.
func TestRealClients_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	router := e.router()
	r := newRubyRun(t, e, hostedSlug)
	work := t.TempDir()
	demo := r.buildGem(filepath.Join(work, "demo"), "kurra-ns-demo", "0.1.0", "")

	// Strict mode: the name is not reserved.
	e.setStrict(t, e.hosted, true)
	out, err := r.cmd(work, "gem", "push", demo, "--host", r.base)
	t.Logf("gem push, strict mode, unreserved name:\n%s", out)
	if err == nil || !strings.Contains(out, "no reservation of this registry covers the gem") || !strings.Contains(out, "strict mode") {
		t.Fatalf("gem against strict mode: err = %v\n%s", err, out)
	}
	e.setStrict(t, e.hosted, false)

	// The guardrail: the name is public on the tenant's mirror.
	e.upstream.setPublic("kurra-ns-demo")
	out, err = r.cmd(work, "gem", "push", demo, "--host", r.base)
	t.Logf("gem push, public name:\n%s", out)
	if err == nil || !strings.Contains(out, "already public") || !strings.Contains(out, "shadow_public_override") {
		t.Fatalf("gem against the guardrail: err = %v\n%s", err, out)
	}
	if hasGem(t, e, e.hosted, "kurra-ns-demo") || everHostedHas(t, e, "kurra-ns-demo") {
		t.Fatal("a refused gem push left a gem or a record")
	}

	// An administrator accepts the shadowing; the push goes through.
	if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "rubygems", "name": "kurra-ns-demo"}); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	r.must(work, "gem", "push", demo, "--host", r.base)

	// The tenant's mirror now refuses the name, whatever the upstream has.
	mirror := newRubyRun(t, e, e.namespace.mirror.Slug)
	out, err = mirror.install("kurra-ns-demo", "0.1.0")
	t.Logf("bundle install through the mirror (err=%v):\n%s", err, out)
	if err == nil {
		t.Fatalf("bundler installed a denied name through the mirror:\n%s", out)
	}
	// The mirror's versions document no longer lists the name, so bundler
	// stops at "could not find" without asking for the gem's info document;
	// a direct request is the 403.
	if !strings.Contains(out, "Could not find gem 'kurra-ns-demo") {
		t.Fatalf("unexpected bundler output through the mirror:\n%s", out)
	}
	if rec := e.mirrorInfo(router, "kurra-ns-demo"); rec.Code != http.StatusForbidden {
		t.Fatalf("direct info request through the mirror: %d", rec.Code)
	}

	// The hosted registry itself still serves it.
	if out, err := r.install("kurra-ns-demo", "0.1.0"); err != nil || !strings.Contains(out, "Installing kurra-ns-demo 0.1.0") {
		t.Fatalf("bundle install from the hosted registry: %v\n%s", err, out)
	}
}
