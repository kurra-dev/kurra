package composerhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions of acme/widgets the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if art.Name == "acme/widgets" && art.Version != "" && b.blocked[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A blocked version is left out of the package's p2 document, so a
// constraint never selects it, from the moment it is blocked; its dist zip is
// still refused. The document carries no Last-Modified, which Composer
// revalidates with and a block would not move.
func TestP2_LeavesOutBlockedVersions(t *testing.T) {
	e := newEnv(t)
	bl := &versionBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = bl
	router := e.router()
	e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
	e.mustUpload(t, router, "1.1.0", pkgZip(t, "acme/widgets"))
	zip := e.zipPath(t, router, "acme/widgets", "1.1.0")

	versions := func() ([]string, *http.Response) {
		t.Helper()
		rec := get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test")
		if rec.Code != http.StatusOK {
			t.Fatalf("p2 = %d %s", rec.Code, rec.Body)
		}
		var doc struct {
			Packages map[string][]struct{ Version string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range doc.Packages["acme/widgets"] {
			out = append(out, v.Version)
		}
		return out, rec.Result()
	}

	got, res := versions()
	if len(got) != 2 {
		t.Fatalf("versions = %v with nothing blocked", got)
	}
	if lm := res.Header.Get("Last-Modified"); lm != "" {
		t.Errorf("Last-Modified = %q with a blocklist configured", lm)
	}

	bl.mu.Lock()
	bl.blocked["1.1.0"] = true
	bl.mu.Unlock()
	if got, _ := versions(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("versions = %v, want the blocked 1.1.0 left out", got)
	}
	if rec := get(router, zip, "kurra_test"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("dist zip of the blocked version = %d, want 451", rec.Code)
	}
}
