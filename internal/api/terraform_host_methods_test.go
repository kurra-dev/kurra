package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestTerraformHost_UnauthorizedCarriesAChallengeAndTheRegistryErrorShape(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	reg := tfHostedRegistry()
	path := "/terraform/modules/v1/acme/vpc/aws/versions"
	for name, token := range map[string]string{"no token": "", "wrong token": "kurra_wrong"} {
		rec := tfHostGet(h, &reg, http.MethodGet, path, token)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", name, rec.Code)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="kurra"` {
			t.Errorf("%s: WWW-Authenticate = %q, want a Bearer challenge", name, got)
		}
		if !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Errorf("%s: body = %s, want the registry protocols' errors shape", name, rec.Body.String())
		}
	}
}

func TestTerraformHost_HeadIsAnsweredOnHostedDocuments(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	for _, path := range []string{
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.0.0/download",
		"/terraform/providers/v1/acme/random/versions",
		"/terraform/providers/v1/acme/random/1.0.0/download/linux/amd64",
		"/.well-known/terraform.json",
	} {
		if rec := tfHostGet(h, &reg, http.MethodHead, path, "kurra_t1"); rec.Code != http.StatusOK {
			t.Errorf("HEAD %s: status = %d, want 200", path, rec.Code)
		}
	}
	// HEAD needs the same token as GET.
	if rec := tfHostGet(h, &reg, http.MethodHead, "/terraform/modules/v1/acme/vpc/aws/versions", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("HEAD without a token: status = %d, want 401", rec.Code)
	}
}

func TestTerraformHost_HeadOnAMirrorDocumentIs405(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	mirror := tfMirrorRegistry()
	rec := tfHostGet(h, &mirror, http.MethodHead, "/terraform/modules/v1/hashicorp/consul/aws/versions", "kurra_t1")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("status = %d, Allow = %q, want 405 with Allow: GET", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestTerraformHost_WriteMethodsAreRefusedClearly(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	path := "/terraform/modules/v1/acme/vpc/aws/versions"
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		spy.calls = nil
		rec := tfHostGet(h, &reg, method, path, "kurra_t1")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status = %d, want 405", method, rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
			t.Errorf("%s: Allow = %q, want GET, HEAD", method, got)
		}
		if !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Errorf("%s: body = %s, want the registry protocols' errors shape", method, rec.Body.String())
		}
		if spy.last() != "unsupported "+method {
			t.Errorf("%s: hosted handler saw %q, want the unsupported call", method, spy.last())
		}
	}

	// The attempt is authenticated first, so it can be attributed.
	if rec := tfHostGet(h, &reg, http.MethodPost, path, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST without a token: status = %d, want 401", rec.Code)
	}
	if rec := tfHostGet(h, &reg, http.MethodPost, path, "kurra_t2"); rec.Code != http.StatusForbidden {
		t.Errorf("POST with another tenant's token: status = %d, want 403", rec.Code)
	}
}

func TestTerraformHost_WriteToDiscoveryNeedsNoToken(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	reg := tfHostedRegistry()
	rec := tfHostGet(h, &reg, http.MethodPost, "/.well-known/terraform.json", "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("status = %d, Allow = %q, want 405 with Allow: GET, HEAD", rec.Code, rec.Header().Get("Allow"))
	}
	if spy.last() != "" {
		t.Errorf("discovery is not an audited route, hosted handler saw %q", spy.last())
	}
}

func TestTerraformHost_WriteToAMirrorIs405WithoutReachingTheHostedHandler(t *testing.T) {
	spy := &spyHosted{}
	h := NewTerraformHostHandler(tfHostDeps(spy))
	mirror := tfMirrorRegistry()
	rec := tfHostGet(h, &mirror, http.MethodPost, "/terraform/modules/v1/hashicorp/consul/aws/versions", "kurra_t1")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("status = %d, Allow = %q, want 405 with Allow: GET, HEAD", rec.Code, rec.Header().Get("Allow"))
	}
	if spy.last() != "" {
		t.Errorf("a mirror write reached the hosted handler: %q", spy.last())
	}
}

func TestTerraformHost_UnknownPathIsAJSON404(t *testing.T) {
	h := NewTerraformHostHandler(tfHostDeps(&spyHosted{}))
	reg := tfHostedRegistry()
	rec := tfHostGet(h, &reg, http.MethodGet, "/nope", "kurra_t1")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"errors"`) {
		t.Fatalf("status = %d, body = %s, want a 404 in the registry error shape", rec.Code, rec.Body.String())
	}
}
