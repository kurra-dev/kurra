package gomodhosted_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the module versions the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if art.Version != "" && b.blocked[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b *versionBlocklist) set(versions ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.blocked = map[string]bool{}
	for _, v := range versions {
		b.blocked[v] = true
	}
}

// A blocked version is left out of @v/list and never chosen by @latest, from
// the moment it is blocked; a requirement that names it still reaches its
// .info and is refused with the reason. With every version blocked, @latest
// is that refusal rather than a missing module.
func TestMeta_LeaveOutBlockedVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		const mod = "example.com/acme/hidden"
		bl := &versionBlocklist{}
		e.gateway.Blocklist = bl
		router := e.router()
		for _, v := range []string{"v1.0.0", "v1.1.0"} {
			e.mustUpload(t, router, mod, v, buildModuleZip(t, mod, v))
		}
		list := func() string {
			t.Helper()
			rec := get(router, goPath(hostedSlug, mod+"/@v/list"))
			requireStatus(t, rec, http.StatusOK)
			return rec.Body.String()
		}
		latest := func() *http.Response {
			t.Helper()
			return get(router, goPath(hostedSlug, mod+"/@latest")).Result()
		}

		if got := list(); got != "v1.0.0\nv1.1.0\n" {
			t.Fatalf("@v/list = %q with nothing blocked", got)
		}

		bl.set("v1.1.0")
		if got := list(); got != "v1.0.0\n" {
			t.Fatalf("@v/list = %q, want the blocked v1.1.0 left out", got)
		}
		res := latest()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"v1.0.0"`) {
			t.Fatalf("@latest = %d %s, want v1.0.0", res.StatusCode, body)
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, mod, "v1.1.0.info")), http.StatusUnavailableForLegalReasons)

		bl.set("v1.0.0", "v1.1.0")
		if res := latest(); res.StatusCode != http.StatusUnavailableForLegalReasons {
			t.Fatalf("@latest with every version blocked = %d, want 451", res.StatusCode)
		}
	})
}
