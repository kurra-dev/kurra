package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// What a mirror learned about versions from its upstream does not carry over
// to another upstream or another credential, so the hook runs before the
// registry changes and only when one of them does.
func TestRegistries_UpstreamOrCredentialChangeResetsMirrorHistory(t *testing.T) {
	var calls []registries.Registry
	var hookErr error
	e := newRegistryEnv(t, func(d *Deps) {
		d.MirrorUpstreamChanged = func(_ context.Context, r registries.Registry) error {
			calls = append(calls, r)
			return hookErr
		}
	})
	credA := e.boundCred(t, "a", publicUpstream)
	credB := e.boundCred(t, "b", publicUpstream)
	body := mirrorBody("npmjs")
	body["upstream_credential_id"] = credA.ID
	r := e.mustCreate(t, body)
	path := registriesPath + "/" + r.ID

	for name, patch := range map[string]map[string]any{
		"rename":          {"display_name": "renamed"},
		"same url":        {"upstream_url": r.UpstreamURL},
		"trailing slash":  {"upstream_url": strings.TrimRight(r.UpstreamURL, "/") + "/"},
		"same credential": {"upstream_credential_id": credA.ID},
	} {
		if rec := e.do(http.MethodPatch, path, "tok-admin", patch); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if len(calls) != 0 {
		t.Fatalf("hook called for a change that keeps the upstream: %d calls", len(calls))
	}

	hookErr = errors.New("store down")
	if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"upstream_credential_id": credB.ID}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("hook failure: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.GetAny(t.Context(), "t1", r.ID); got.UpstreamCredentialID != credA.ID {
		t.Fatalf("a failed reset still changed the credential to %q", got.UpstreamCredentialID)
	}

	hookErr, calls = nil, nil
	if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"upstream_credential_id": credB.ID}); rec.Code != http.StatusOK {
		t.Fatalf("credential change: %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || calls[0].ID != r.ID || calls[0].TenantID != "t1" || calls[0].UpstreamCredentialID != credA.ID {
		t.Fatalf("hook calls = %+v, want one for the registry as it was before the change", calls)
	}

	other := e.mustCreate(t, mirrorBody("other"))
	calls = nil
	if rec := e.do(http.MethodPatch, registriesPath+"/"+other.ID, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.40/"}); rec.Code != http.StatusOK {
		t.Fatalf("repoint: %d %s", rec.Code, rec.Body.String())
	}
	if len(calls) != 1 || calls[0].ID != other.ID || calls[0].UpstreamURL != other.UpstreamURL {
		t.Fatalf("hook calls = %+v, want one for the repointed mirror", calls)
	}
}
