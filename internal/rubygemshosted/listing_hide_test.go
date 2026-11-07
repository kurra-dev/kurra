package rubygemshosted_test

import (
	"context"
	"crypto/md5" //nolint:gosec // the compact index's own checksum
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ecosystemBlocklist blocks the gem versions the test names, and answers for
// the whole ecosystem at once as the enterprise blocklist does.
type ecosystemBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool // "name version"
}

func (b *ecosystemBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if _, blocked := b.snapshot().Blocked(art.Name, art.Version); blocked {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b *ecosystemBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return b.snapshot(), nil
}

func (b *ecosystemBlocklist) snapshot() blockSet {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := blockSet{}
	for k := range b.blocked {
		s[k] = true
	}
	return s
}

type blockSet map[string]bool

func (s blockSet) Blocked(name, version string) (policy.Verdict, bool) {
	if !s[name+" "+version] {
		return policy.Verdict{}, false
	}
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}}, true
}

func (s blockSet) Fingerprint() string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	return strings.Join(keys, ",")
}

// A blocked version is marked in the versions document as a yanked one is and
// left out of the gem's info document, whose checksum the versions document
// gives, so Bundler resolves around it as around a yanked version; its .gem is
// still refused.
func TestCompactIndex_BlockedVersionIsYanked(t *testing.T) {
	e := newEnv(t)
	bl := &ecosystemBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = bl
	router := e.router()
	for _, v := range []string{"1.0.0", "1.1.0"} {
		mustPush(t, router, buildGem(t, gemOpts{name: "kurra-test", version: v, payload: v}))
	}
	versionsLine := func() string {
		t.Helper()
		rec := get(router, hostedURL+"/versions")
		if rec.Code != http.StatusOK {
			t.Fatalf("versions = %d", rec.Code)
		}
		for _, line := range strings.Split(rec.Body.String(), "\n") {
			if strings.HasPrefix(line, "kurra-test ") {
				return line
			}
		}
		t.Fatalf("versions does not list kurra-test:\n%s", rec.Body)
		return ""
	}
	info := func() string {
		t.Helper()
		rec := get(router, hostedURL+"/info/kurra-test")
		if rec.Code != http.StatusOK {
			t.Fatalf("info = %d", rec.Code)
		}
		return rec.Body.String()
	}
	checksumMatches := func(line, body string) bool {
		fields := strings.Fields(line)
		sum := md5.Sum([]byte(body)) //nolint:gosec // the compact index's own checksum
		return len(fields) == 3 && fields[2] == hex.EncodeToString(sum[:])
	}

	if line := versionsLine(); strings.Fields(line)[1] != "1.0.0,1.1.0" || !checksumMatches(line, info()) {
		t.Fatalf("with nothing blocked: %q", line)
	}

	bl.mu.Lock()
	bl.blocked["kurra-test 1.1.0"] = true
	bl.mu.Unlock()
	line, body := versionsLine(), info()
	if strings.Fields(line)[1] != "1.0.0,-1.1.0" {
		t.Fatalf("versions line = %q, want 1.1.0 marked yanked", line)
	}
	if strings.Contains(body, "1.1.0 ") || !strings.Contains(body, "1.0.0 ") {
		t.Fatalf("info still lists the blocked version:\n%s", body)
	}
	if !checksumMatches(line, body) {
		t.Fatalf("versions checksum does not match the info served: %q", line)
	}
	if rec := get(router, hostedURL+"/gems/kurra-test-1.1.0.gem"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("download of the blocked version = %d, want 451", rec.Code)
	}
}
