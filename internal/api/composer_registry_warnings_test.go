package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// The seeded Packagist mirror reports that its GitHub dist downloads are
// anonymous, on the list and on a single registry; no other default does but
// the Docker Hub one, which has its own.
func TestSeededPackagistMirrorCarriesTheAnonymousDistWarning(t *testing.T) {
	e := newRegistryEnv(t)
	if _, err := registries.EnsureSeedMirrors(context.Background(), e.store, "t1"); err != nil {
		t.Fatalf("EnsureSeedMirrors: %v", err)
	}
	var packagist registries.Registry
	for _, r := range listRegistriesFor(t, e, "t1", "tok-admin") {
		switch {
		case r.Slug == "packagist":
			packagist = r
		case r.SeedKey == "docker-hub":
			// The anonymous Docker Hub default asks for a credential.
			if len(r.Warnings) != 1 || !r.CredentialRecommended {
				t.Errorf("%s: warnings %v, credential_recommended %v", r.Slug, r.Warnings, r.CredentialRecommended)
			}
		default:
			if len(r.Warnings) != 0 {
				t.Errorf("%s has warnings %v", r.Slug, r.Warnings)
			}
		}
	}
	if len(packagist.Warnings) != 1 {
		t.Fatalf("packagist warnings = %v, want one", packagist.Warnings)
	}

	rec := e.do(http.MethodGet, registriesPath+"/"+packagist.ID, "tok-admin", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: status %d: %s", rec.Code, rec.Body.String())
	}
	var got registries.Registry
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 1 {
		t.Fatalf("get warnings = %v, want one", got.Warnings)
	}
}
