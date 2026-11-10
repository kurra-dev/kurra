package api

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted PyPI, npm or Maven registry lists the signers it accepts
// attestations from. Changing the list is an audited event that carries the
// list it replaced, an unchanged list is not, and a mirror takes none.
func TestRegistries_AttestationPublishers(t *testing.T) {
	e := newRegistryEnv(t)
	hosted := func(ecosystem, slug string, settings map[string]any) map[string]any {
		return map[string]any{"ecosystem": ecosystem, "kind": "hosted", "slug": slug, "settings": settings}
	}
	acme := []any{"https://github.com/acme/*"}

	for _, ecosystem := range []string{"npm", "maven", "pypi"} {
		r := e.mustCreate(t, hosted(ecosystem, ecosystem+"-pinned", map[string]any{"attestation_publishers": acme}))
		if got := registries.AttestationPublishers(r.Settings); len(got) != 1 || got[0] != "https://github.com/acme/*" {
			t.Fatalf("%s: created list = %v", ecosystem, got)
		}
	}
	if n := countAction(e.auditActions(), audit.ActionRegistryAttestationPublishers); n != 3 {
		t.Fatalf("audit events after creating three pinned registries = %d: %v", n, e.auditActions())
	}

	plain := e.mustCreate(t, hosted("npm", "plain", nil))
	if n := countAction(e.auditActions(), audit.ActionRegistryAttestationPublishers); n != 3 {
		t.Fatalf("a registry with no list wrote an audit event: %v", e.auditActions())
	}

	path := registriesPath + "/" + plain.ID
	update := func(token string, settings map[string]any) int {
		return e.do(http.MethodPatch, path, token, map[string]any{"settings": settings}).Code
	}
	if code := update("tok-admin", map[string]any{"attestation_publishers": acme}); code != http.StatusOK {
		t.Fatalf("setting the list: %d", code)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryAttestationPublishers ||
		auditFieldJSON(last, "changes") != `{"attestation_publishers":{"new":["https://github.com/acme/*"],"old":[]}}` {
		t.Fatalf("last audit event = %+v", last)
	}

	before := len(e.auditActions())
	if code := update("tok-admin", map[string]any{"attestation_publishers": acme}); code != http.StatusOK {
		t.Fatalf("repeat: %d", code)
	}
	if got := countAction(e.auditActions()[before:], audit.ActionRegistryAttestationPublishers); got != 0 {
		t.Fatalf("an unchanged list wrote %d audit events", got)
	}

	if code := update("tok-admin", map[string]any{"attestation_publishers": []any{"https://github.com/acme/*", "https://github.com/other/*"}}); code != http.StatusOK {
		t.Fatalf("widening: %d", code)
	}
	last = e.audit.events[len(e.audit.events)-1]
	if auditFieldJSON(last, "changes") != `{"attestation_publishers":{"new":["https://github.com/acme/*","https://github.com/other/*"],"old":["https://github.com/acme/*"]}}` {
		t.Fatalf("widening audit event = %+v", last)
	}

	if code := update("tok-admin", map[string]any{}); code != http.StatusOK {
		t.Fatalf("clearing: %d", code)
	}
	last = e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryAttestationPublishers || auditFieldJSON(last, "changes") != `{"attestation_publishers":{"new":[],"old":["https://github.com/acme/*","https://github.com/other/*"]}}` {
		t.Fatalf("clearing audit event = %+v", last)
	}

	if code := update("tok-reader", map[string]any{"attestation_publishers": acme}); code != http.StatusForbidden {
		t.Fatalf("reader update: %d", code)
	}
	if code := update("tok-admin", map[string]any{"attestation_publishers": "https://github.com/acme/*"}); code != http.StatusUnprocessableEntity {
		t.Fatalf("a string instead of a list: %d", code)
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{
		"ecosystem": "pypi", "kind": "mirror", "slug": "pm", "upstream_url": publicUpstream,
		"settings": map[string]any{"attestation_publishers": acme},
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a mirror takes no publisher list: status %d: %s", rec.Code, rec.Body.String())
	}
}
