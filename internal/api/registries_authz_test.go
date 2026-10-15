package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// credsRoleToken is a role that may manage registries but not credentials.
const credsRoleToken = "tok-admin-no-purge"

func TestRegistries_CredentialRefNeedsCredentialsWrite(t *testing.T) {
	e := newRegistryEnv(t)
	cred, _ := e.creds.Create(t.Context(), "t1", upstreamCredNew("c1"))

	body := mirrorBody("npmjs")
	body["upstream_credential_id"] = cred.ID
	rec := e.do(http.MethodPost, registriesPath, credsRoleToken, body)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"forbidden"`) {
		t.Fatalf("create with credential, no credential-write permission: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, registriesPath, credsRoleToken, mirrorBody("npmjs")); rec.Code != http.StatusCreated {
		t.Fatalf("create without credential: %d %s", rec.Code, rec.Body.String())
	}
	body["slug"] = "other"
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", body); rec.Code != http.StatusCreated {
		t.Fatalf("create with credential as admin: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistries_UpdateCredentialNeedsCredentialsWrite(t *testing.T) {
	e := newRegistryEnv(t)
	cred, _ := e.creds.Create(t.Context(), "t1", upstreamCredNew("c1"))
	plain := e.mustCreate(t, mirrorBody("plain"))
	body := mirrorBody("withcred")
	body["upstream_credential_id"] = cred.ID
	withCred := e.mustCreate(t, body)

	patch := func(id, token string, b map[string]any) int {
		return e.do(http.MethodPatch, registriesPath+"/"+id, token, b).Code
	}
	if got := patch(plain.ID, credsRoleToken, map[string]any{"upstream_credential_id": cred.ID}); got != http.StatusForbidden {
		t.Fatalf("attach credential without permission: %d", got)
	}
	if got := patch(withCred.ID, credsRoleToken, map[string]any{"upstream_credential_id": ""}); got != http.StatusForbidden {
		t.Fatalf("clear credential without permission: %d", got)
	}
	if got := patch(withCred.ID, credsRoleToken, map[string]any{"upstream_url": "https://93.184.216.34/other"}); got != http.StatusForbidden {
		t.Fatalf("repoint credentialed mirror without permission: %d", got)
	}
	if got := patch(plain.ID, credsRoleToken, map[string]any{"upstream_url": "https://93.184.216.34/other"}); got != http.StatusOK {
		t.Fatalf("repoint uncredentialed mirror: %d", got)
	}
	if got := patch(withCred.ID, credsRoleToken, map[string]any{"display_name": "renamed"}); got != http.StatusOK {
		t.Fatalf("unrelated update of credentialed mirror: %d", got)
	}
	if got := patch(withCred.ID, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.34/other"}); got != http.StatusOK {
		t.Fatalf("repoint credentialed mirror as admin: %d", got)
	}
}

func TestRegistries_MirrorQuota(t *testing.T) {
	cases := []struct {
		name      string
		tenantMax int
		licMax    int
	}{
		{"tenant limit", 2, 0},
		{"license limit", 0, 2},
		{"license below tenant limit", 5, 2},
		{"tenant below license limit", 2, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newRegistryEnv(t, func(d *Deps) {
				d.Tenancy = &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", MaxUpstreams: tc.tenantMax}}}
				d.Entitlement = &fakeEntitlementChecker{limits: entitlement.Limits{MaxUpstreams: tc.licMax}}
			})
			a := e.mustCreate(t, mirrorBody("a"))
			e.mustCreate(t, mirrorBody("b"))

			rec := e.do(http.MethodPost, registriesPath, "tok-admin", mirrorBody("c"))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "quota_exceeded") || !strings.Contains(rec.Body.String(), "(2)") {
				t.Fatalf("create over limit: %d %s", rec.Code, rec.Body.String())
			}

			// A removed mirror frees a slot; restoring into a full tenant is refused.
			if rec := e.do(http.MethodDelete, registriesPath+"/"+a.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
				t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
			}
			e.mustCreate(t, mirrorBody("c"))
			rec = e.do(http.MethodPost, registriesPath+"/"+a.ID+"/restore", "tok-admin", nil)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "quota_exceeded") {
				t.Fatalf("restore over limit: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestRegistries_MirrorQuotaZeroIsUnlimited(t *testing.T) {
	e := newRegistryEnv(t, func(d *Deps) {
		d.Tenancy = &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1"}}}
	})
	for _, slug := range []string{"a", "b", "c"} {
		e.mustCreate(t, mirrorBody(slug))
	}
}
