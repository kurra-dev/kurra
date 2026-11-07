package helmhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ecosystemBlocklist blocks the chart versions the test names, and answers
// for the whole ecosystem at once as the enterprise blocklist does.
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

// A blocked chart version is left out of the classic index.yaml, so a
// dependency's range never selects it, from the moment it is blocked; the
// index's ETag moves with it.
func TestClassicIndex_LeavesOutBlockedVersions(t *testing.T) {
	s := newStack(t)
	bl := &ecosystemBlocklist{blocked: map[string]bool{}}
	s.gateway.Blocklist = bl
	for i, v := range []string{"1.0.0", "1.1.0"} {
		chart := newChart(t, "mychart", v, "a")
		created := created1
		if i == 1 {
			created = created2
		}
		if rec := s.push(s.regA.Hostname, "member", "mychart", chart, created); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", v, rec.Code, rec.Body)
		}
	}
	index := func() (string, string) {
		t.Helper()
		got, rec := s.indexVersions(s.regA, "member")
		if rec.Code != http.StatusOK {
			t.Fatalf("index.yaml = %d", rec.Code)
		}
		return strings.Join(got["mychart"], " "), rec.Header().Get("ETag")
	}
	got, before := index()
	if got != "1.1.0 1.0.0" {
		t.Fatalf("index with nothing blocked: %q", got)
	}

	bl.mu.Lock()
	bl.blocked["mychart 1.1.0"] = true
	bl.mu.Unlock()
	got, after := index()
	if got != "1.0.0" {
		t.Fatalf("index = %q, want the blocked 1.1.0 left out", got)
	}
	if after == before {
		t.Fatal("the ETag did not change with what is blocked")
	}
}

// A blocked chart version is left out of the OCI tag list too, its tag
// written with an underscore for a plus.
func TestTagList_LeavesOutBlockedVersions(t *testing.T) {
	s := newStack(t)
	bl := &ecosystemBlocklist{blocked: map[string]bool{}}
	s.gateway.Blocklist = bl
	for i, v := range []string{"1.0.0", "1.1.0+build.1"} {
		created := created1
		if i == 1 {
			created = created2
		}
		if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", v, "a"), created); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", v, rec.Code, rec.Body)
		}
	}
	tags := func() string {
		t.Helper()
		rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/tags/list", "readonly", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("tags/list = %d %s", rec.Code, rec.Body)
		}
		var body struct{ Tags []string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return strings.Join(body.Tags, " ")
	}
	if got := tags(); got != "1.0.0 1.1.0_build.1" {
		t.Fatalf("tags with nothing blocked: %q", got)
	}
	bl.mu.Lock()
	bl.blocked["mychart 1.1.0+build.1"] = true
	bl.mu.Unlock()
	if got := tags(); got != "1.0.0" {
		t.Fatalf("tags = %q, want the blocked version left out", got)
	}
}

// A block on one chart version refuses every way of pulling it: by its tag,
// by its manifest's digest and by its chart archive's digest. The version
// left unblocked is served each way.
func TestOCIRead_ABlockedVersionIsRefusedByTagAndDigest(t *testing.T) {
	s := newStack(t)
	bl := &ecosystemBlocklist{blocked: map[string]bool{}}
	s.gateway.Blocklist = bl
	allowed := newChart(t, "mychart", "1.0.0", "a")
	blocked := newChart(t, "mychart", "1.1.0+build.1", "b")
	for _, p := range []struct {
		c       chart
		created string
	}{{allowed, created1}, {blocked, created2}} {
		if rec := s.push(s.regA.Hostname, "member", "mychart", p.c, p.created); rec.Code != http.StatusCreated {
			t.Fatalf("push = %d %s", rec.Code, rec.Body)
		}
	}
	bl.mu.Lock()
	bl.blocked["mychart 1.1.0+build.1"] = true
	bl.mu.Unlock()

	for _, tc := range []struct {
		what, path string
		want       int
	}{
		{"the blocked tag", "/v2/mychart/manifests/1.1.0_build.1", http.StatusUnavailableForLegalReasons},
		{"the blocked manifest by digest", "/v2/mychart/manifests/" + sum(blocked.manifest(created2)), http.StatusUnavailableForLegalReasons},
		{"the blocked chart archive", "/v2/mychart/blobs/" + sum(blocked.archive), http.StatusUnavailableForLegalReasons},
		{"the allowed tag", "/v2/mychart/manifests/1.0.0", http.StatusOK},
		{"the allowed manifest by digest", "/v2/mychart/manifests/" + sum(allowed.manifest(created1)), http.StatusOK},
		{"the allowed chart archive", "/v2/mychart/blobs/" + sum(allowed.archive), http.StatusOK},
	} {
		if got := s.do(s.regA.Hostname, http.MethodGet, tc.path, "readonly", nil, "Accept", "application/vnd.oci.image.manifest.v1+json").Code; got != tc.want {
			t.Errorf("%s = %d, want %d", tc.what, got, tc.want)
		}
	}
}
