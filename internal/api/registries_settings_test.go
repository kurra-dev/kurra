package api

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted PyPI registry takes the attestation policy as a setting, validated
// on create and on update; nothing else is accepted there.
func TestRegistries_PyPIAttestationSettings(t *testing.T) {
	e := newRegistryEnv(t)
	hosted := func(slug string, settings any) map[string]any {
		return map[string]any{"ecosystem": "pypi", "kind": "hosted", "slug": slug, "settings": settings}
	}

	for _, policy := range []string{"ignore", "accept", "require-valid"} {
		r := e.mustCreate(t, hosted("h-"+policy, map[string]any{"attestations": policy}))
		if registries.AttestationPolicy(r.Settings) != policy {
			t.Fatalf("created settings = %v, want policy %s", r.Settings, policy)
		}
	}

	bad := []struct {
		name     string
		settings any
		field    string
	}{
		{"unknown policy", map[string]any{"attestations": "strict"}, "settings.attestations"},
		{"not a string", map[string]any{"attestations": true}, "settings.attestations"},
		{"unknown setting", map[string]any{"verify": "yes"}, "settings.verify"},
	}
	for _, tc := range bad {
		t.Run("create "+tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", hosted("bad", tc.settings))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if b := decodeErr(t, rec); b.Error.Code != CodeValidationError || b.Error.Details[0].Field != tc.field {
				t.Fatalf("error = %+v, want field %s", b.Error, tc.field)
			}
		})
	}
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{
		"ecosystem": "pypi", "kind": "mirror", "slug": "m", "upstream_url": publicUpstream, "settings": map[string]any{"attestations": "accept"},
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a mirror takes no attestation policy: status %d: %s", rec.Code, rec.Body.String())
	}

	// Update validates the same way, and the new policy is stored.
	r := e.mustCreate(t, hosted("h-update", nil))
	if registries.AttestationPolicy(r.Settings) != registries.AttestationsAccept {
		t.Fatalf("default policy = %q, want accept", registries.AttestationPolicy(r.Settings))
	}
	path := registriesPath + "/" + r.ID
	for _, tc := range bad {
		if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"settings": tc.settings}); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("update %s: status %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"settings": map[string]any{"attestations": "require-valid"}}); rec.Code != http.StatusOK {
		t.Fatalf("update: status %d: %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); registries.AttestationPolicy(got.Settings) != registries.AttestationsRequireValid {
		t.Fatalf("stored settings = %v", got.Settings)
	}

	// A mirror cannot be given one by update either, and no ecosystem takes a
	// key it has no setting of.
	m := e.mustCreate(t, map[string]any{"ecosystem": "pypi", "kind": "mirror", "slug": "pm", "upstream_url": publicUpstream})
	if rec := e.do(http.MethodPatch, registriesPath+"/"+m.ID, "tok-admin", map[string]any{"settings": map[string]any{"attestations": "accept"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mirror update: status %d", rec.Code)
	}
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{"ecosystem": "cargo", "kind": "hosted", "slug": "n", "settings": map[string]any{"anything": 1}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("cargo with an unknown setting: status %d: %s", rec.Code, rec.Body.String())
	}
	if b := decodeErr(t, rec); b.Error.Code != CodeValidationError || b.Error.Details[0].Field != "settings.anything" {
		t.Fatalf("error = %+v, want field settings.anything", b.Error)
	}

	// Hosted npm and Maven take the same policy as PyPI.
	e.mustCreate(t, map[string]any{"ecosystem": "npm", "kind": "hosted", "slug": "n2", "settings": map[string]any{"attestations": "require-valid"}})
	e.mustCreate(t, map[string]any{"ecosystem": "maven", "kind": "hosted", "slug": "m2", "settings": map[string]any{"attestations": "require-valid"}})
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", map[string]any{
		"ecosystem": "npm", "kind": "hosted", "slug": "n3", "settings": map[string]any{"attestations": "required"},
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("npm with an unknown policy: status %d: %s", rec.Code, rec.Body.String())
	}

	// Changing the policy is an admin action: a reader token cannot.
	if rec := e.do(http.MethodPatch, path, "tok-reader", map[string]any{"settings": map[string]any{"attestations": "ignore"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("reader update: status %d", rec.Code)
	}
}
