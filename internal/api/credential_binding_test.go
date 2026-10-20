package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// boundCred creates a credential of t1 bound to allowed.
func (e *registryEnv) boundCred(t *testing.T, name string, allowed ...string) upstreamcred.Credential {
	t.Helper()
	in := upstreamCredNew(name)
	in.AllowedUpstreams = allowed
	c, err := e.creds.Create(t.Context(), "t1", in)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func errField(t *testing.T, body string) string {
	t.Helper()
	var b errBody
	if err := json.Unmarshal([]byte(body), &b); err != nil || len(b.Error.Details) == 0 {
		t.Fatalf("no field error in %s", body)
	}
	return b.Error.Details[0].Field
}

func TestCreateRegistry_UnboundCredentialIs422(t *testing.T) {
	e := newRegistryEnv(t)
	cred := e.boundCred(t, "narrow", "https://93.184.216.34/npm")

	body := mirrorBody("elsewhere")
	body["upstream_url"] = "https://93.184.216.99/npm"
	body["upstream_credential_id"] = cred.ID
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", body)
	if rec.Code != http.StatusUnprocessableEntity || errField(t, rec.Body.String()) != "upstream_credential_id" {
		t.Fatalf("other host: %d %s", rec.Code, rec.Body.String())
	}

	body["upstream_url"] = "https://93.184.216.34/npm-evil"
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", body); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("sibling path: %d %s", rec.Code, rec.Body.String())
	}

	body["upstream_url"] = "https://93.184.216.34/npm/team"
	if rec := e.do(http.MethodPost, registriesPath, "tok-admin", body); rec.Code != http.StatusCreated {
		t.Fatalf("below the binding: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCreateRegistry_UnboundEmptyBindingCredentialIs422(t *testing.T) {
	e := newRegistryEnv(t)
	cred := e.boundCred(t, "legacy", "https://93.184.216.34")
	// A credential migrated with no referencing registry has no binding.
	row := e.creds.rows[cred.ID]
	row.AllowedUpstreams = []string{}
	e.creds.rows[cred.ID] = row

	body := mirrorBody("legacy")
	body["upstream_credential_id"] = cred.ID
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "bind it with its secret first") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateRegistry_CredentialBinding(t *testing.T) {
	e := newRegistryEnv(t)
	cred := e.boundCred(t, "bound", "https://93.184.216.34/npm")
	body := mirrorBody("credentialed")
	body["upstream_credential_id"] = cred.ID
	r := e.mustCreate(t, body)
	p := registriesPath + "/" + r.ID

	t.Run("repoint outside the binding", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.99/npm"})
		if rec.Code != http.StatusUnprocessableEntity || errField(t, rec.Body.String()) != "upstream_url" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		got, _ := e.store.GetAny(t.Context(), "t1", r.ID)
		if got.UpstreamURL != publicUpstream {
			t.Fatalf("upstream changed to %s", got.UpstreamURL)
		}
	})
	t.Run("repoint inside the binding", func(t *testing.T) {
		if rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.34/npm/team"}); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("swap to a credential bound elsewhere", func(t *testing.T) {
		other := e.boundCred(t, "other", "https://93.184.216.99")
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_credential_id": other.ID})
		if rec.Code != http.StatusUnprocessableEntity || errField(t, rec.Body.String()) != "upstream_credential_id" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("the same patch moves the url and the credential", func(t *testing.T) {
		both := e.boundCred(t, "both", "https://93.184.216.50")
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{
			"upstream_url": "https://93.184.216.50/npm", "upstream_credential_id": both.ID,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		// And a new url that only the old credential covered is refused.
		rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_url": "https://93.184.216.34/npm"})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("url covered only by the previous credential: %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("detach always works", func(t *testing.T) {
		if rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"upstream_credential_id": ""}); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("attach an unbound credential to a plain mirror", func(t *testing.T) {
		plain := e.mustCreate(t, mirrorBody("plain"))
		other := e.boundCred(t, "far", "https://93.184.216.99")
		rec := e.do(http.MethodPatch, registriesPath+"/"+plain.ID, "tok-admin", map[string]any{"upstream_credential_id": other.ID})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestCreateCredential_AllowedUpstreamsRequired(t *testing.T) {
	e := newUpstreamCredEnv(t)
	base := func(allowed any) map[string]any {
		return map[string]any{"name": "n", "scheme": "bearer", "secret": "s", "allowed_upstreams": allowed}
	}
	for name, allowed := range map[string]any{
		"null":              nil,
		"empty":             []string{},
		"query":             []string{"https://h.example.com/repo?x=1"},
		"fragment":          []string{"https://h.example.com/repo#x"},
		"user info":         []string{"https://u:p@h.example.com"},
		"ftp":               []string{"ftp://h.example.com"},
		"dot segment":       []string{"https://h.example.com/a/../b"},
		"tomcat path param": []string{"https://h.example.com/repo-a/..;/repo-b"},
		"percent escape":    []string{"https://h.example.com/repo%2e%2e"},
		"empty segment":     []string{"https://h.example.com/a//b"},
		"relative":          []string{"h.example.com/repo"},
		"too many":          strings.Split(strings.Repeat("https://h.example.com,", 26), ","),
	} {
		t.Run(name, func(t *testing.T) {
			rec := e.do(http.MethodPost, credsPath, "tok-admin", base(allowed))
			if rec.Code != http.StatusUnprocessableEntity || errField(t, rec.Body.String()) != "allowed_upstreams" {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
		})
	}
	rec := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "n", "scheme": "bearer", "secret": "s", "allowed_upstreams": nil})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing: %d", rec.Code)
	}

	// Canonicalised, de-duplicated and sorted in the response and the list.
	rec = e.do(http.MethodPost, credsPath, "tok-admin", base([]string{"HTTPS://B.example.com:443/repo/", "https://a.example.com", "https://b.example.com/repo"}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var c upstreamcred.Credential
	_ = json.Unmarshal(rec.Body.Bytes(), &c)
	if got := strings.Join(c.AllowedUpstreams, " "); got != "https://a.example.com https://b.example.com/repo" {
		t.Fatalf("allowed_upstreams = %q", got)
	}
	rec = e.do(http.MethodGet, credsPath, "tok-admin", nil)
	if !strings.Contains(rec.Body.String(), `"allowed_upstreams":["https://a.example.com","https://b.example.com/repo"]`) {
		t.Fatalf("list: %s", rec.Body.String())
	}
}

func TestUpdateCredential_Rebinding(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreateBound(t, "rebind", "https://a.example.com", "https://b.example.com")
	p := credsPath + "/" + c.ID

	t.Run("widening without the secret", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{"https://a.example.com", "https://b.example.com", "https://evil.example.com"}})
		if rec.Code != http.StatusUnprocessableEntity || errField(t, rec.Body.String()) != "secret" {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("replacing an entry without the secret", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{"https://evil.example.com"}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("narrowing needs no secret", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{"https://a.example.com/team"}})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allowed_upstreams":["https://a.example.com/team"]`) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("widening with the secret", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"secret": "new-secret", "allowed_upstreams": []string{"https://c.example.com"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("an invalid list is refused", func(t *testing.T) {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("a registry outside the new list blocks narrowing", func(t *testing.T) {
		e.seedMirror("reg-a", "https://c.example.com/npm")
		e.store.refs[c.ID] = []string{"reg-a"}
		e.store.regURLs["reg-a"] = "https://c.example.com/npm"
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{"https://c.example.com/other"}})
		if rec.Code != http.StatusConflict {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if f := decodeErr(t, rec).Error.Details; len(f) != 1 || f[0].Field != "registry_id" || f[0].Message != "reg-a" {
			t.Fatalf("details = %+v", f)
		}
		if rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"allowed_upstreams": []string{"https://c.example.com/npm"}}); rec.Code != http.StatusOK {
			t.Fatalf("narrowing that still covers the registry: %d %s", rec.Code, rec.Body.String())
		}
	})
}
