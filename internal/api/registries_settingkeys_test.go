package api

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The three ecosystems whose mirrors used to take any key at all.
var keyCheckedMirrors = []string{registries.NPM, registries.PyPI, registries.Maven}

// legacyKey is a setting no code reads, as an older kurra accepted it.
const legacyKey = "legacy_flag"

// seedDirty stores a registry holding legacyKey straight through the store,
// the way a row written before the key was refused looks.
func (e *registryEnv) seedDirty(t *testing.T, eco, kind, slug string) registries.Registry {
	t.Helper()
	reg := registries.Registry{
		TenantID: "t1", Ecosystem: ecosystem.Ecosystem(eco), Kind: registries.Kind(kind), Slug: slug, DisplayName: slug,
		Settings: map[string]any{legacyKey: true},
	}
	if kind == "mirror" {
		reg.UpstreamURL = publicUpstream
	}
	r, err := e.store.Create(t.Context(), reg)
	if err != nil {
		t.Fatalf("seed %s %s: %v", eco, kind, err)
	}
	return r
}

func (e *registryEnv) storedSettings(t *testing.T, id string) map[string]any {
	t.Helper()
	r, err := e.store.GetAny(t.Context(), "t1", id)
	if err != nil {
		t.Fatalf("GetAny: %v", err)
	}
	return r.Settings
}

// Creating a registry with a key its ecosystem has no setting of is a 422
// naming the key, whatever the ecosystem and kind.
func TestRegistries_EveryShapeRefusesAnUnknownSetting(t *testing.T) {
	e := newRegistryEnv(t)
	for _, eco := range registries.Ecosystems {
		for _, kind := range []string{"mirror", "hosted"} {
			t.Run(eco+"/"+kind, func(t *testing.T) {
				rec := e.do(http.MethodPost, registriesPath, "tok-admin",
					deliveryBody(ecosystem.Ecosystem(eco), kind, "zz-"+eco+"-"+kind, map[string]any{"no_such_setting": 1}))
				requireDeliveryFieldError(t, rec, "settings.no_such_setting")
			})
		}
	}
	page, err := e.store.List(t.Context(), "t1", registries.ListFilter{})
	if err != nil || len(page.Records) != 0 {
		t.Fatalf("refused creates left %d registries (err %v)", len(page.Records), err)
	}
}

// A mirror of npm, PyPI or Maven takes delivery_mode and nothing else, on
// create and on update, and a refusal changes nothing.
func TestRegistries_MirrorsOfNPMPyPIMavenTakeOnlyDeliveryMode(t *testing.T) {
	for _, eco := range keyCheckedMirrors {
		t.Run(eco, func(t *testing.T) {
			e := newRegistryEnv(t)
			wantMessage := "is not a setting of " + map[string]string{"npm": "an npm", "pypi": "a pypi", "maven": "a maven"}[eco] +
				" registry; the only one is delivery_mode"

			rec := e.do(http.MethodPost, registriesPath, "tok-admin", deliveryBody(ecosystem.Ecosystem(eco), "mirror", "bad", map[string]any{"note": "x"}))
			if apiErr := requireDeliveryFieldError(t, rec, "settings.note"); apiErr.Details[0].Message != wantMessage {
				t.Fatalf("message = %q, want %q", apiErr.Details[0].Message, wantMessage)
			}

			r := e.mustCreate(t, deliveryBody(ecosystem.Ecosystem(eco), "mirror", "ok", map[string]any{"delivery_mode": "proxy"}))
			path := registriesPath + "/" + r.ID
			for _, tc := range []struct {
				settings map[string]any
				field    string
			}{
				{map[string]any{"note": "x"}, "settings.note"},
				{map[string]any{"delivery_mode": "proxy", "note": "x"}, "settings.note"},
				{map[string]any{"attestations": "accept"}, "settings.attestations"},
				{map[string]any{"signing": "tenant"}, "settings.signing"},
			} {
				requireDeliveryFieldError(t, e.do(http.MethodPatch, path, "tok-admin", map[string]any{"settings": tc.settings}), tc.field)
			}
			if got := e.storedSettings(t, r.ID); len(got) != 1 || got["delivery_mode"] != "proxy" {
				t.Fatalf("a refused update changed the settings to %v", got)
			}
			e.patchSettings(t, r.ID, map[string]any{})
			if got := e.storedSettings(t, r.ID); len(got) != 0 {
				t.Fatalf("settings after {} = %v, want none", got)
			}
		})
	}
}

// Hosted registries of the same three ecosystems keep taking their own keys.
func TestRegistries_HostedNPMPyPIMavenKeepTheirKeys(t *testing.T) {
	for _, eco := range keyCheckedMirrors {
		t.Run(eco, func(t *testing.T) {
			e := newRegistryEnv(t)
			r := e.mustCreate(t, deliveryBody(ecosystem.Ecosystem(eco), "hosted", "h", map[string]any{"attestations": "require-valid", "delivery_mode": "proxy"}))
			if got := e.storedSettings(t, r.ID); got["attestations"] != "require-valid" {
				t.Fatalf("stored settings = %v", got)
			}
		})
	}
}

// A mirror that holds a key stored before it was refused keeps working: only a
// write of its settings is checked, and the repair is a write without the key.
func TestRegistries_StoredKeysOfNPMPyPIMavenMirrorsAreGrandfathered(t *testing.T) {
	for _, eco := range keyCheckedMirrors {
		t.Run(eco, func(t *testing.T) {
			e := newRegistryEnv(t)
			r := e.seedDirty(t, eco, "mirror", "dirty")
			path := registriesPath + "/" + r.ID

			if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"display_name": "renamed"}); rec.Code != http.StatusOK {
				t.Fatalf("rename: status %d: %s", rec.Code, rec.Body.String())
			}
			if got := e.storedSettings(t, r.ID); got[legacyKey] != true {
				t.Fatalf("settings after a rename = %v, want the stored key kept", got)
			}
			body := map[string]any{"delivery_mode": "proxy", legacyKey: true}
			requireDeliveryFieldError(t, e.do(http.MethodPatch, path, "tok-admin", map[string]any{"settings": body}), "settings."+legacyKey)

			e.patchSettings(t, r.ID, map[string]any{"delivery_mode": "proxy"})
			if got := e.storedSettings(t, r.ID); len(got) != 1 || got["delivery_mode"] != "proxy" {
				t.Fatalf("settings after the repair = %v, want just delivery_mode", got)
			}
		})
	}
}
