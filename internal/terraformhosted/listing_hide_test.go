package terraformhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// versionBlocklist blocks the module versions the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if art.Name == terraformpackage.ModuleName(nsAcme, modVPC, sysAWS) && art.Version != "" && b.blocked[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A blocked module version is left out of the version list, so a constraint
// never selects it, from the moment it is blocked; its archive is still
// refused.
func TestModuleVersions_LeaveOutBlocked(t *testing.T) {
	e := newEnv(t)
	bl := &versionBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = bl
	for _, v := range []string{"1.0.0", "1.1.0"} {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, v, moduleArchive(t, v))
	}
	listed := func() []string {
		t.Helper()
		rec := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner)
		if rec.Code != http.StatusOK {
			t.Fatalf("versions = %d %s", rec.Code, rec.Body)
		}
		var doc struct {
			Modules []struct {
				Versions []struct{ Version string }
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range doc.Modules[0].Versions {
			out = append(out, v.Version)
		}
		return out
	}
	if got := listed(); len(got) != 2 {
		t.Fatalf("versions = %v with nothing blocked", got)
	}
	archive := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.1.0")

	bl.mu.Lock()
	bl.blocked["1.1.0"] = true
	bl.mu.Unlock()
	if got := listed(); len(got) != 1 || got[0] != "1.0.0" {
		t.Fatalf("versions = %v, want the blocked 1.1.0 left out", got)
	}
	if rec := e.get(e.hosted, archive, ""); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("archive of the blocked version = %d, want 451", rec.Code)
	}
	// The download answer refuses it too, with the reason, before handing out
	// a location.
	rec := e.get(e.hosted, downloadPath(nsAcme, modVPC, sysAWS, "1.1.0"), tokenOwner)
	if rec.Code != http.StatusUnavailableForLegalReasons || rec.Header().Get("X-Terraform-Get") != "" || !strings.Contains(rec.Body.String(), "flagged by review") {
		t.Errorf("download of the blocked version = %d %q, want 451 with the reason and no location", rec.Code, rec.Body)
	}
}
