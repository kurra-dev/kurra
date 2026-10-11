package composerhosted_test

import (
	"net/http"
	"strings"
	"testing"
)

// The real composer against a mirror that denies a name the tenant hosts, and
// the answers of the upload route (which has no composer client): what each
// prints or returns is what the documentation quotes.
func TestRealComposer_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	client, router := newComposerClient(t, e)
	demo := buildZip(t, zipSpec{name: "acme/demo", payload: "demo"})

	// Strict mode: the vendor is not reserved. The upload route answers in the
	// admin API's error envelope.
	e.setStrict(t, e.hosted, true)
	rec := e.upload(t, router, e.hosted, "1.0.0", demo)
	t.Logf("upload, strict mode, unreserved vendor: %d %s", rec.Code, rec.Body.String())
	if msg := requireError(t, rec, http.StatusForbidden); !strings.Contains(msg, "no reservation of this registry covers the vendor") {
		t.Fatalf("strict mode refusal: %s", msg)
	}
	e.setStrict(t, e.hosted, false)

	// The guardrail: the name is public on the tenant's mirror.
	e.upstream.setPublic("acme/demo")
	rec = e.upload(t, router, e.hosted, "1.0.0", demo)
	t.Logf("upload, public name: %d %s", rec.Code, rec.Body.String())
	if msg := requireError(t, rec, http.StatusConflict); !strings.Contains(msg, "already public") || !strings.Contains(msg, "shadow_public_override") {
		t.Fatalf("guardrail refusal: %s", msg)
	}
	if hasPackage(t, e, e.hosted, "acme/demo") || everHostedHas(t, e, "acme/demo") {
		t.Fatal("a refused upload left a package or a record")
	}

	// An administrator accepts the shadowing; the upload goes through.
	if rec := e.apiCall(router, http.MethodPut, "/shadow-overrides", tokenAdmin, map[string]string{"ecosystem": "composer", "name": "acme/demo"}); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	e.mustUploadTo(t, router, e.hosted, "acme/demo", "1.0.0")

	// The tenant's mirror now refuses the name, whatever the upstream has.
	res := client.runProject(project{
		repositories: []any{client.hostedRepo(mirrorSlug), map[string]any{"packagist.org": false}},
		require:      map[string]string{"acme/demo": "*"}, auth: client.basicAuth("kurra_test"),
		script: "composer update --no-interaction --no-progress --no-install --no-scripts --no-plugins 2>&1",
	})
	t.Logf("composer through the mirror (err=%v):\n%s", res.err, res.output)
	if res.err == nil || res.lockedPackage("acme/demo") != nil {
		t.Fatalf("composer resolved a denied name through the mirror:\n%s", res.output)
	}
	if !strings.Contains(res.output, "403") {
		t.Fatalf("composer's output does not show the mirror's 403:\n%s", res.output)
	}

	// The hosted registry itself still serves it.
	if res := client.run(hostedSlug, "kurra_test", "stable", map[string]string{"acme/demo": "^1.0"}); res.err != nil || res.lockedPackage("acme/demo") == nil {
		t.Fatalf("install from the hosted registry: %v\n%s", res.err, res.output)
	}
}
