package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
)

// fakeHostnameVerifier knows which names point at which platform hostname,
// and records every check it is asked for.
type fakeHostnameVerifier struct {
	mu      sync.Mutex
	records map[string]string // hostname -> platform hostname it points at
	wait    time.Duration     // when set, every check is rate limited
	checked []string
}

func (f *fakeHostnameVerifier) VerifyClaim(_ context.Context, c registries.HostnameClaim) error {
	tenantID, hostname, target := c.TenantID, c.Hostname, c.Target
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, tenantID+"/"+hostname+"->"+target)
	if f.wait > 0 {
		return &registries.RateLimitedError{Wait: f.wait}
	}
	if f.records[hostname] != target {
		return &registries.VerifyError{Hostname: hostname, Target: target, Challenge: registries.HostnameChallengeRecord(c.Token), Reason: "the name has no CNAME record"}
	}
	return nil
}

func (f *fakeHostnameVerifier) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.checked)
}

func verifyingEnv(t *testing.T, v *fakeHostnameVerifier) *registryEnv {
	t.Helper()
	return hostnameEnv(t, func(d *Deps) {
		d.RegistryHostnameVerify = hostnameVerifyCNAME
		d.RegistryHostnameVerifier = v
	})
}

func TestRegistryHostnames_CreateVerifiesTheCNAME(t *testing.T) {
	v := &fakeHostnameVerifier{records: map[string]string{"docker.acme.com": "hub.registry.example.com"}}
	e := verifyingEnv(t, v)

	// The record is not there: the 422 says what to add, naming the target.
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", dockerBody("other", "docker.acme.com"))
	if rec.Code != http.StatusUnprocessableEntity || decodeErr(t, rec).Error.Details[0].Field != "hostname" ||
		!strings.Contains(rec.Body.String(), "docker.acme.com CNAME other.registry.example.com") ||
		!strings.Contains(rec.Body.String(), "_kurra-challenge.docker.acme.com TXT kurra-verify=token-of-t1") {
		t.Fatalf("wrong target: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.store.FindByHostname(t.Context(), "docker.acme.com"); err == nil {
		t.Fatal("an unverified hostname was claimed")
	}

	// The record points at this registry's platform hostname, which the slug
	// makes: it is known before the registry exists.
	r := e.mustCreate(t, dockerBody("hub", "docker.acme.com"))
	if r.Hostname != "docker.acme.com" {
		t.Fatalf("created = %+v", r)
	}
	if got := v.calls(); !slices.Equal(got, []string{"t1/docker.acme.com->other.registry.example.com", "t1/docker.acme.com->hub.registry.example.com"}) {
		t.Errorf("verifier calls = %v", got)
	}

	// With the slug derived, the target is derived with it.
	v.records["docker.example.org"] = "docker-example-org.registry.example.com"
	if r = e.mustCreate(t, dockerBody("", "docker.example.org")); r.Slug != "docker-example-org" {
		t.Errorf("created = %+v", r)
	}
}

func TestRegistryHostnames_VerificationIsSkippedWhereNotNeeded(t *testing.T) {
	v := &fakeHostnameVerifier{records: map[string]string{}}
	e := verifyingEnv(t, v)

	// Under the base domain: no proof.
	e.mustCreate(t, dockerBody("hub", "acme.registry.example.com"))
	// No hostname: nothing to prove.
	e.mustCreate(t, dockerBody("plain", ""))
	if got := v.calls(); len(got) != 0 {
		t.Fatalf("verifier called for %v", got)
	}

	// Off: any valid name, no lookup.
	off := hostnameEnv(t, func(d *Deps) { d.RegistryHostnameVerifier = v })
	off.mustCreate(t, dockerBody("hub", "docker.acme.com"))
	if got := v.calls(); len(got) != 0 {
		t.Errorf("verifier called with verification off: %v", got)
	}
}

func TestRegistryHostnames_UpdateVerifiesOnlyANewName(t *testing.T) {
	v := &fakeHostnameVerifier{records: map[string]string{}}
	e := verifyingEnv(t, v)
	r := e.mustCreate(t, dockerBody("hub", ""))
	p := registriesPath + "/" + r.ID
	change := func(host string) *http.Response {
		return e.do(http.MethodPatch, p, "tok-admin", map[string]any{"hostname": host, "confirm_hostname_change": host}).Result()
	}

	if resp := change("docker.acme.com"); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("no record: %d", resp.StatusCode)
	}
	if got, _ := e.store.Get(t.Context(), "t1", r.ID); got.Hostname != "hub.registry.example.com" {
		t.Fatalf("an unverified hostname was claimed: %+v", got)
	}

	v.records["docker.acme.com"] = "hub.registry.example.com"
	if resp := change("docker.acme.com"); resp.StatusCode != http.StatusOK {
		t.Fatalf("with the record: %d", resp.StatusCode)
	}
	// Going back and forth among names the registry holds proves nothing new.
	before := len(v.calls())
	for _, h := range []string{"hub.registry.example.com", "docker.acme.com"} {
		if resp := change(h); resp.StatusCode != http.StatusOK {
			t.Fatalf("switch to %s: %d", h, resp.StatusCode)
		}
	}
	if got := len(v.calls()); got != before {
		t.Errorf("verified %d more times for names already held", got-before)
	}
}

func TestRegistryHostnames_VerificationRateLimitIs429(t *testing.T) {
	v := &fakeHostnameVerifier{records: map[string]string{}, wait: 1500 * time.Millisecond}
	e := verifyingEnv(t, v)
	rec := e.do(http.MethodPost, registriesPath, "tok-admin", dockerBody("hub", "docker.acme.com"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "2" ||
		decodeErr(t, rec).Error.Code != CodeRateLimited {
		t.Fatalf("%d retry-after %q: %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
}

func TestRegistryHostnames_ChallengeIsTheTenantsOwn(t *testing.T) {
	e := verifyingEnv(t, &fakeHostnameVerifier{})
	rec := e.do(http.MethodGet, hostnamesPath+"challenge", "tok-admin", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"record_label":"_kurra-challenge"`) ||
		!strings.Contains(rec.Body.String(), `"record_value":"kurra-verify=token-of-t1"`) {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	other := strings.Replace(hostnamesPath, "/t1/", "/t2/", 1)
	if rec := e.do(http.MethodGet, other+"challenge", "tok-admin", nil); rec.Code != http.StatusForbidden {
		t.Errorf("another tenant's challenge: %d %s", rec.Code, rec.Body.String())
	}
}
