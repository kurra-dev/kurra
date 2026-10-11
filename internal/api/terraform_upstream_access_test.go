package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A mirror the upstream access check denies is refused on every route family,
// the self-authenticating archive downloads included, and nothing reaches the
// upstream.
func TestTerraformMirror_UpstreamAccessDenied(t *testing.T) {
	env := newTFMirrorEnv(t)
	zip, shasums, _ := env.providerLocations(t, tfHostA)
	module := env.moduleLocation(t, tfHostA)
	if rec := env.archive(tfHostA, zip); rec.Code != http.StatusOK {
		t.Fatalf("zip with no checker: status = %d", rec.Code)
	}
	before := env.a.totalHits()

	access := &stubUpstreamAccess{allow: false}
	env.deps.UpstreamAccess = access
	env.rebuild()

	for _, path := range []string{
		"/terraform/providers/v1/acme/widget/versions",
		"/terraform/providers/v1/acme/widget/1.0.0/download/linux/amd64",
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.0.0/download",
	} {
		rec := env.get(tfHostA, path)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("GET %s: status = %d body %s, want 403 in the registry error shape", path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{zip, shasums, module} {
		rec := env.archive(tfHostA, path)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"errors"`) {
			t.Fatalf("GET %s: status = %d body %s, want 403 in the registry error shape", path, rec.Code, rec.Body)
		}
	}
	if env.a.totalHits() != before {
		t.Fatalf("%d requests reached the upstream although access was denied", env.a.totalHits()-before)
	}
	for _, id := range access.ids {
		if id != env.regA.ID {
			t.Fatalf("access checked for %q, want the mirror %q", id, env.regA.ID)
		}
	}

	// Discovery is unauthenticated by design and names no upstream.
	if rec := env.get(tfHostA, "/.well-known/terraform.json"); rec.Code != http.StatusOK {
		t.Fatalf("discovery: status = %d, want 200", rec.Code)
	}
}

func TestTerraformMirror_UpstreamAccessAllowedAndFailingClosed(t *testing.T) {
	env := newTFMirrorEnv(t)
	access := &stubUpstreamAccess{allow: true}
	env.deps.UpstreamAccess = access
	env.rebuild()

	zip, _, _ := env.providerLocations(t, tfHostA)
	if rec := env.archive(tfHostA, zip); rec.Code != http.StatusOK {
		t.Fatalf("zip with access allowed: status = %d body %s", rec.Code, rec.Body)
	}
	if access.calls == 0 {
		t.Fatal("the checker was never asked")
	}

	access.err = errors.New("lookup failed")
	before := env.a.totalHits()
	if rec := env.get(tfHostA, "/terraform/providers/v1/acme/widget/versions"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("a failing checker: status = %d, want 500", rec.Code)
	}
	if env.a.totalHits() != before {
		t.Fatal("a request reached the upstream after the checker failed")
	}
}

// A hosted registry has no upstream, so the check does not apply to it.
func TestTerraformHosted_UpstreamAccessNotApplied(t *testing.T) {
	spy := &spyHosted{}
	deps := tfHostDeps(spy)
	access := &stubUpstreamAccess{allow: false}
	deps.UpstreamAccess = access
	reg := tfHostedRegistry()
	rec := tfHostGet(NewTerraformHostHandler(deps), &reg, http.MethodGet, "/terraform/modules/v1/acme/vpc/aws/versions", "kurra_t1")
	if rec.Code == http.StatusForbidden {
		t.Fatalf("status = %d body %s, want the hosted registry to answer", rec.Code, rec.Body)
	}
	if access.calls != 0 {
		t.Fatalf("the checker was asked %d times for a hosted registry", access.calls)
	}
}
