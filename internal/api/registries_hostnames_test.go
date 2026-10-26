package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	hostnamesPath = "/api/v1/tenants/t1/registry-hostnames/"
	consoleHost   = "console.acme.test"
)

// hostnameEnv is a registry env whose deployment has a registry base domain,
// the default ceilings and, unless mutate says otherwise, DNS verification
// switched off.
func hostnameEnv(t *testing.T, mutate ...func(*Deps)) *registryEnv {
	t.Helper()
	return newRegistryEnv(t, append([]func(*Deps){func(d *Deps) {
		d.RegistryBaseDomain = string(fakeHostsBase)
		d.BaseURL = "https://" + consoleHost
		d.Ceilings = entitlement.DefaultCeilings
		d.RegistryHostnameVerify = hostnameVerifyOff
	}}, mutate...)...)
}

func dockerBody(slug, hostname string) map[string]any {
	b := map[string]any{"ecosystem": "docker", "kind": "mirror", "upstream_url": publicUpstream}
	if slug != "" {
		b["slug"] = slug
	}
	if hostname != "" {
		b["hostname"] = hostname
	}
	return b
}

func hostNames(r registries.Registry) []string {
	var out []string
	for _, h := range r.Hostnames {
		out = append(out, h.Hostname)
	}
	return out
}

func TestRegistryHostnames_CreateWithHostname(t *testing.T) {
	e := hostnameEnv(t)

	// A label under the base domain.
	r := e.mustCreate(t, dockerBody("hub", "acme.registry.example.com"))
	if r.Hostname != "acme.registry.example.com" || r.Slug != "hub" {
		t.Fatalf("created = %+v", r)
	}
	if got := hostNames(r); !slices.Equal(got, []string{"acme.registry.example.com", "hub.registry.example.com"}) {
		t.Fatalf("hostnames = %v", got)
	}
	if !r.Hostnames[0].Primary || r.Hostnames[0].Kind != registries.HostnameCustom || r.Hostnames[1].Kind != registries.HostnamePlatform {
		t.Errorf("hostnames = %+v", r.Hostnames)
	}

	// A customer-owned name, with the slug derived from it.
	r = e.mustCreate(t, dockerBody("", "Docker.Acme.com"))
	if r.Hostname != "docker.acme.com" || r.Slug != "docker-acme-com" {
		t.Fatalf("created = %+v", r)
	}
	if got := hostNames(r); !slices.Equal(got, []string{"docker.acme.com", "docker-acme-com.registry.example.com"}) {
		t.Errorf("hostnames = %v", got)
	}
	if !slices.Contains(e.auditActions(), audit.ActionRegistryCreate) ||
		!strings.Contains(e.audit.events[len(e.audit.events)-1].Detail, "hostname=docker.acme.com") {
		t.Errorf("audit = %+v", e.audit.events)
	}

	// Without a hostname nothing changes: the platform host is the only one.
	r = e.mustCreate(t, dockerBody("plain", ""))
	if r.Hostname != "plain.registry.example.com" || len(r.Hostnames) != 1 {
		t.Errorf("created = %+v", r)
	}
}

func TestRegistryHostnames_CreateRefusals(t *testing.T) {
	e := hostnameEnv(t)
	e.mustCreate(t, dockerBody("held", "held.registry.example.com"))
	e.mustCreate(t, dockerBody("", "docker.taken.com"))

	cases := []struct {
		name  string
		body  map[string]any
		code  int
		field string
	}{
		{"hostname on a path-addressed registry", map[string]any{"ecosystem": "npm", "kind": "mirror", "slug": "n", "hostname": "n.acme.com", "upstream_url": publicUpstream}, http.StatusUnprocessableEntity, "hostname"},
		{"a registrable domain", dockerBody("a", "acme.com"), http.StatusUnprocessableEntity, "hostname"},
		{"an IP address", dockerBody("a", "10.1.2.3"), http.StatusUnprocessableEntity, "hostname"},
		{"a port", dockerBody("a", "docker.acme.com:5000"), http.StatusUnprocessableEntity, "hostname"},
		{"a reserved label under the base domain", dockerBody("a", "www.registry.example.com"), http.StatusUnprocessableEntity, "hostname"},
		{"the server's own address", dockerBody("a", consoleHost), http.StatusUnprocessableEntity, "hostname"},
		{"no slug and no hostname", dockerBody("", ""), http.StatusUnprocessableEntity, "slug"},
		{"a hostname held by another registry", dockerBody("b", "held.registry.example.com"), http.StatusConflict, "hostname"},
		{"a customer-owned hostname held by another registry", dockerBody("c", "docker.taken.com"), http.StatusConflict, "hostname"},
		{"a derived slug that is taken", dockerBody("", "docker.taken.com"), http.StatusConflict, "slug"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, registriesPath, "tok-admin", tc.body)
			if rec.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.code, rec.Body.String())
			}
			if b := decodeErr(t, rec); len(b.Error.Details) == 0 || b.Error.Details[0].Field != tc.field {
				t.Errorf("error = %+v, want field %q", b.Error, tc.field)
			}
		})
	}
}

// Without the proof the deployment asks for, only names under the base domain
// can be claimed.
func TestRegistryHostnames_CustomerOwnedNeedsVerification(t *testing.T) {
	for _, mode := range []string{"", hostnameVerifyCNAME} {
		e := hostnameEnv(t, func(d *Deps) { d.RegistryHostnameVerify = mode })
		rec := e.do(http.MethodPost, registriesPath, "tok-admin", dockerBody("a", "docker.acme.com"))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "DNS verification") {
			t.Errorf("mode %q: %d %s", mode, rec.Code, rec.Body.String())
		}
		if rec = e.do(http.MethodPost, registriesPath, "tok-admin", dockerBody("b", "acme.registry.example.com")); rec.Code != http.StatusCreated {
			t.Errorf("mode %q, name under the base domain: %d %s", mode, rec.Code, rec.Body.String())
		}
	}
}

func TestRegistryHostnames_UpdateNeedsConfirmation(t *testing.T) {
	e := hostnameEnv(t)
	r := e.mustCreate(t, dockerBody("hub", ""))
	p := registriesPath + "/" + r.ID
	before := len(e.audit.events)

	// The warning names both hosts and says what to resend.
	rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "docker.acme.com"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	b := decodeErr(t, rec)
	if b.Error.Details[0].Field != "confirm_hostname_change" ||
		!strings.Contains(b.Error.Message, "hub.registry.example.com") ||
		!strings.Contains(b.Error.Message, "docker.acme.com") ||
		!strings.Contains(strings.ToLower(b.Error.Message), "lockfile") {
		t.Fatalf("error = %+v", b.Error)
	}
	// A confirmation of another name is no confirmation.
	rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "docker.acme.com", "confirm_hostname_change": "other.acme.com"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong confirmation: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.Get(t.Context(), "t1", r.ID); got.Hostname != "hub.registry.example.com" || len(e.audit.events) != before {
		t.Fatalf("an unconfirmed change was applied: %+v", got)
	}

	rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "Docker.Acme.com", "confirm_hostname_change": "docker.acme.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeRegistry(t, rec.Body.Bytes())
	if got.Hostname != "docker.acme.com" ||
		!slices.Equal(hostNames(got), []string{"docker.acme.com", "hub.registry.example.com"}) {
		t.Fatalf("updated = %+v", got)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if last.Action != audit.ActionRegistryHostnameChange ||
		!strings.Contains(last.Detail, "hostname=docker.acme.com") || !strings.Contains(last.Detail, "previous=hub.registry.example.com") {
		t.Errorf("audit = %+v", last)
	}

	// The same hostname again is nothing to confirm.
	if rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "docker.acme.com"}); rec.Code != http.StatusOK {
		t.Errorf("repeat: %d %s", rec.Code, rec.Body.String())
	}
	// Going back to a host the registry holds still asks for confirmation.
	if rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "hub.registry.example.com"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("back to the platform host unconfirmed: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "hub.registry.example.com", "confirm_hostname_change": "hub.registry.example.com"})
	if rec.Code != http.StatusOK || decodeRegistry(t, rec.Body.Bytes()).Hostname != "hub.registry.example.com" {
		t.Errorf("back to the platform host: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistryHostnames_UpdateRefusals(t *testing.T) {
	e := hostnameEnv(t)
	r := e.mustCreate(t, dockerBody("hub", ""))
	e.mustCreate(t, dockerBody("other", "taken.registry.example.com"))
	n := e.mustCreate(t, mirrorBody("npmjs"))
	p := registriesPath + "/" + r.ID

	cases := []struct {
		name string
		path string
		body map[string]any
		code int
	}{
		{"other fields in the same request", p, map[string]any{"hostname": "a.acme.com", "confirm_hostname_change": "a.acme.com", "display_name": "x"}, http.StatusUnprocessableEntity},
		{"a confirmation without a hostname", p, map[string]any{"confirm_hostname_change": "a.acme.com"}, http.StatusUnprocessableEntity},
		{"a hostname held by another registry", p, map[string]any{"hostname": "taken.registry.example.com", "confirm_hostname_change": "taken.registry.example.com"}, http.StatusConflict},
		{"an invalid hostname", p, map[string]any{"hostname": "acme.com", "confirm_hostname_change": "acme.com"}, http.StatusUnprocessableEntity},
		{"the server's own address", p, map[string]any{"hostname": consoleHost, "confirm_hostname_change": consoleHost}, http.StatusUnprocessableEntity},
		{"a path-addressed registry", registriesPath + "/" + n.ID, map[string]any{"hostname": "a.acme.com", "confirm_hostname_change": "a.acme.com"}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if rec := e.do(http.MethodPatch, tc.path, "tok-admin", tc.body); rec.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.code, rec.Body.String())
			}
		})
	}
	if rec := e.do(http.MethodPatch, p, "tok-reader", map[string]any{"hostname": "a.acme.com", "confirm_hostname_change": "a.acme.com"}); rec.Code != http.StatusForbidden {
		t.Errorf("reader: %d", rec.Code)
	}
	if rec := e.do(http.MethodPatch, "/api/v1/tenants/t2/registries/"+r.ID, "tok-admin-t2", map[string]any{"hostname": "a.acme.com", "confirm_hostname_change": "a.acme.com"}); rec.Code != http.StatusNotFound {
		t.Errorf("another tenant's registry: %d", rec.Code)
	}
	// A customer-owned name is refused where the deployment cannot verify it.
	e2 := hostnameEnv(t, func(d *Deps) { d.RegistryHostnameVerify = hostnameVerifyCNAME })
	r2 := e2.mustCreate(t, dockerBody("hub", ""))
	rec := e2.do(http.MethodPatch, registriesPath+"/"+r2.ID, "tok-admin", map[string]any{"hostname": "a.acme.com", "confirm_hostname_change": "a.acme.com"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "DNS verification") {
		t.Errorf("unverifiable name: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistryHostnames_Limit(t *testing.T) {
	e := hostnameEnv(t, func(d *Deps) {
		d.Ceilings = entitlement.Ceilings{MaxRegistryHostnames: 2}
	})
	r := e.mustCreate(t, dockerBody("hub", "one.registry.example.com"))
	p := registriesPath + "/" + r.ID
	change := func(host string) *http.Response {
		rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": host, "confirm_hostname_change": host})
		return rec.Result()
	}

	if resp := change("two.registry.example.com"); resp.StatusCode != http.StatusOK {
		t.Fatalf("second custom host: %d", resp.StatusCode)
	}
	rec := e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": "three.registry.example.com", "confirm_hostname_change": "three.registry.example.com"})
	if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded ||
		!strings.Contains(rec.Body.String(), "custom hostname limit (2)") {
		t.Fatalf("third custom host: %d %s", rec.Code, rec.Body.String())
	}
	// Hosts the registry already holds, and the platform host, are free.
	if resp := change("one.registry.example.com"); resp.StatusCode != http.StatusOK {
		t.Errorf("back to a held host: %d", resp.StatusCode)
	}
	if resp := change("hub.registry.example.com"); resp.StatusCode != http.StatusOK {
		t.Errorf("platform host: %d", resp.StatusCode)
	}

	// A license can raise the limit.
	licensed := hostnameEnv(t, func(d *Deps) {
		d.Ceilings = entitlement.Ceilings{MaxRegistryHostnames: 1}
		d.Entitlement = &fakeEntitlementChecker{limits: entitlement.Limits{MaxRegistryHostnames: 3}}
	})
	lr := licensed.mustCreate(t, dockerBody("hub", "one.registry.example.com"))
	for _, h := range []string{"two.registry.example.com", "three.registry.example.com"} {
		rec := licensed.do(http.MethodPatch, registriesPath+"/"+lr.ID, "tok-admin", map[string]any{"hostname": h, "confirm_hostname_change": h})
		if rec.Code != http.StatusOK {
			t.Fatalf("licensed %s: %d %s", h, rec.Code, rec.Body.String())
		}
	}
}

func TestRegistryHostnames_GetAndListShowHostnames(t *testing.T) {
	e := hostnameEnv(t)
	r := e.mustCreate(t, dockerBody("hub", "acme.registry.example.com"))
	e.mustCreate(t, mirrorBody("npmjs"))

	rec := e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-reader", nil)
	if got := decodeRegistry(t, rec.Body.Bytes()); !slices.Equal(hostNames(got), []string{"acme.registry.example.com", "hub.registry.example.com"}) {
		t.Errorf("get = %s", rec.Body.String())
	}

	rec = e.do(http.MethodGet, registriesPath, "tok-reader", nil)
	var list struct {
		Data []registries.Registry `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, got := range list.Data {
		switch got.Ecosystem {
		case "docker":
			if len(got.Hostnames) != 2 {
				t.Errorf("docker registry hostnames = %+v", got.Hostnames)
			}
		default:
			if len(got.Hostnames) != 0 {
				t.Errorf("%s registry has hostnames: %+v", got.Ecosystem, got.Hostnames)
			}
		}
	}
}

func TestRegistryHostnames_Release(t *testing.T) {
	e := hostnameEnv(t)
	r := e.mustCreate(t, dockerBody("hub", "old.registry.example.com"))
	if rec := e.do(http.MethodPatch, registriesPath+"/"+r.ID, "tok-admin", map[string]any{
		"hostname": "docker.acme.com", "confirm_hostname_change": "docker.acme.com",
	}); rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	release := func(token, host, confirm string) *http.Response {
		path := hostnamesPath + host
		if confirm != "" {
			path += "?confirm=" + confirm
		}
		return e.do(http.MethodDelete, path, token, nil).Result()
	}

	// The warning comes first, and says what releasing does.
	rec := e.do(http.MethodDelete, hostnamesPath+"old.registry.example.com", "tok-admin", nil)
	if rec.Code != http.StatusUnprocessableEntity || decodeErr(t, rec).Error.Details[0].Field != "confirm" ||
		!strings.Contains(rec.Body.String(), "fail to connect") {
		t.Fatalf("unconfirmed: %d %s", rec.Code, rec.Body.String())
	}
	if resp := release("tok-admin", "old.registry.example.com", "other.registry.example.com"); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("wrong confirmation: %d", resp.StatusCode)
	}
	if resp := release("tok-reader", "old.registry.example.com", "old.registry.example.com"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("reader: %d", resp.StatusCode)
	}
	if resp := release("tok-admin-t2", "old.registry.example.com", "old.registry.example.com"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("another tenant: %d", resp.StatusCode) // the path names tenant t1
	}

	// The primary and the platform host stay.
	for _, host := range []string{"docker.acme.com", "hub.registry.example.com"} {
		if resp := release("tok-admin", host, host); resp.StatusCode != http.StatusConflict {
			t.Errorf("release %s: %d, want 409", host, resp.StatusCode)
		}
	}
	if resp := release("tok-admin", "nobody.acme.com", "nobody.acme.com"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown host: %d", resp.StatusCode)
	}

	before := len(e.audit.events)
	if resp := release("tok-admin", "OLD.registry.example.com", "old.registry.example.com"); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("release: %d", resp.StatusCode)
	}
	last := e.audit.events[len(e.audit.events)-1]
	if len(e.audit.events) != before+1 || last.Action != audit.ActionRegistryHostnameRelease ||
		!strings.Contains(last.Detail, "hostname=old.registry.example.com") {
		t.Errorf("audit = %+v", last)
	}
	got := decodeRegistry(t, e.do(http.MethodGet, registriesPath+"/"+r.ID, "tok-reader", nil).Body.Bytes())
	if !slices.Equal(hostNames(got), []string{"docker.acme.com", "hub.registry.example.com"}) {
		t.Errorf("hostnames after release = %v", hostNames(got))
	}
	if resp := release("tok-admin", "old.registry.example.com", "old.registry.example.com"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("releasing twice: %d", resp.StatusCode)
	}
}
