package mavenhosted_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions of com.acme:billing the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if art.Name == groupID+":"+artifact && art.Version != "" && b.blocked[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A blocked version is left out of the artifact's maven-metadata.xml, latest
// and release included, so a version range never selects it; a dependency
// that names it still reaches its files and is refused with the reason. With a
// blocklist the document carries no Last-Modified, which a block would not
// move.
func TestMetadata_LeavesOutBlockedVersions(t *testing.T) {
	e := newEnv(t)
	bl := &versionBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = bl
	router := e.router()
	deployRelease(t, router, "1.0.0")
	deployRelease(t, router, "1.1.0")

	metadata := func() (string, *http.Response) {
		t.Helper()
		rec := get(router, hostedURL+"/"+gaDir+"maven-metadata.xml")
		requireStatus(t, rec, http.StatusOK)
		return rec.Body.String(), rec.Result()
	}

	body, res := metadata()
	if !strings.Contains(body, "<version>1.1.0</version>") || !strings.Contains(body, "<release>1.1.0</release>") {
		t.Fatalf("metadata with nothing blocked:\n%s", body)
	}
	if lm := res.Header.Get("Last-Modified"); lm != "" {
		t.Errorf("Last-Modified = %q with a blocklist configured", lm)
	}
	before := res.Header.Get("ETag")

	bl.mu.Lock()
	bl.blocked["1.1.0"] = true
	bl.mu.Unlock()
	body, res = metadata()
	if strings.Contains(body, "1.1.0") {
		t.Fatalf("metadata still names the blocked 1.1.0:\n%s", body)
	}
	if !strings.Contains(body, "<release>1.0.0</release>") || !strings.Contains(body, "<latest>1.0.0</latest>") {
		t.Fatalf("latest and release do not fall back to 1.0.0:\n%s", body)
	}
	if res.Header.Get("ETag") == before {
		t.Fatal("the ETag did not change with the versions listed")
	}
	requireStatus(t, get(router, hostedURL+"/"+filePath("1.1.0", artifact+"-1.1.0.jar")), http.StatusUnavailableForLegalReasons)
	requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", artifact+"-1.0.0.jar")), http.StatusOK)
}
