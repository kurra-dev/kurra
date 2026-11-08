package cargohosted_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.blocked[art.Version] && art.Ecosystem == "cargo" && art.Name == "my-crate" && art.Hosted {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A version the blocklist blocks stays in the index, marked yanked, so cargo
// resolves a requirement around it from the moment it is blocked; the ETag
// moves with what is marked, and no Last-Modified lets a client skip that.
func TestIndex_MarksBlockedVersionsYanked(t *testing.T) {
	e := newEnv(t)
	blocklist := &versionBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = blocklist
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: []byte("one")})
	mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.1.0"), crate: []byte("two")})

	const path = hostedURL + "/my/-c/my-crate"
	index := func() (map[string]bool, *http.Response) {
		t.Helper()
		rec := get(router, path, "kurra_test")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET index = %d %s", rec.Code, rec.Body)
		}
		yanked := map[string]bool{}
		sc := bufio.NewScanner(strings.NewReader(rec.Body.String()))
		for sc.Scan() {
			var line struct {
				Vers   string `json:"vers"`
				Yanked bool   `json:"yanked"`
			}
			if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
				t.Fatal(err)
			}
			yanked[line.Vers] = line.Yanked
		}
		return yanked, rec.Result()
	}

	yanked, res := index()
	if yanked["1.0.0"] || yanked["1.1.0"] {
		t.Fatalf("yanked = %v with nothing blocked", yanked)
	}
	if lm := res.Header.Get("Last-Modified"); lm != "" {
		t.Errorf("Last-Modified = %q with a blocklist configured; a new block would not move it", lm)
	}
	before := res.Header.Get("ETag")

	blocklist.mu.Lock()
	blocklist.blocked["1.1.0"] = true
	blocklist.mu.Unlock()
	yanked, res = index()
	if !yanked["1.1.0"] || yanked["1.0.0"] {
		t.Fatalf("yanked = %v, want only 1.1.0", yanked)
	}
	if res.Header.Get("ETag") == before {
		t.Fatal("the ETag did not change with what is marked")
	}
	if rec := get(router, hostedURL+"/api/v1/crates/my-crate/1.1.0/download", "kurra_test"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("download of the blocked version = %d, want 451", rec.Code)
	}
}
