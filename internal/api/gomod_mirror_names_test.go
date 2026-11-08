package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// recordingGoBlocklist records the name and version of every artifact the
// gateway asks it about, and blocks the modules in block.
type recordingGoBlocklist struct {
	mu    sync.Mutex
	seen  []registry.Artifact
	block map[string]bool
}

func (r *recordingGoBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, art)
	if r.block[art.Name] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked by an admin"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (r *recordingGoBlocklist) names() (names, versions []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.seen {
		names = append(names, a.Name)
		versions = append(versions, a.Version)
	}
	return names, versions
}

func goNamesEnv(t *testing.T, block ...string) (*goMirrorEnv, *recordingGoBlocklist) {
	t.Helper()
	env := newGoMirrorEnv(t)
	bl := &recordingGoBlocklist{block: map[string]bool{}}
	for _, b := range block {
		bl.block[b] = true
	}
	env.deps.Gateway.Blocklist = bl
	return env, bl
}

// Every control sees a Go module by its own spelling, however the go command
// escaped it; the cached object stays under the escaped key.
func TestGoMirror_ControlsSeeTheModulesOwnSpelling(t *testing.T) {
	env, bl := goNamesEnv(t)
	base := "/go/mirror-a/github.com/!azure/x"
	for _, p := range []string{
		base + "/@v/v1.0.0-!r!c1.mod",
		base + "/@v/v1.0.0-!r!c1.zip",
		base + "/@v/v1.0.0-!r!c1.info",
		base + "/@latest",
		base + "/@v/list",
	} {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %q", p, rec.Code, rec.Body.String())
		}
	}
	names, versions := bl.names()
	if len(names) == 0 {
		t.Fatal("the blocklist was never asked")
	}
	for i, n := range names {
		if n != "github.com/Azure/x" {
			t.Errorf("blocklist asked about name %q, want github.com/Azure/x", n)
		}
		// v1.0.0 is the version the upstream's list and @latest answer.
		if v := versions[i]; v != "" && v != "v1.0.0-RC1" && v != "v1.0.0" {
			t.Errorf("blocklist asked about version %q, want v1.0.0-RC1", v)
		}
	}
	if !slices.Contains(versions, "v1.0.0-RC1") {
		t.Errorf("no content request carried the version: %v", versions)
	}

	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Objects) != 3 {
		t.Fatalf("objects = %v, want the three files", page.Objects)
	}
	for _, o := range page.Objects {
		if !strings.Contains(o.Key, "github.com/!azure/x/v1.0.0-!r!c1/") {
			t.Errorf("object key %q is not under the escaped spelling", o.Key)
		}
	}
}

// A governance block on the module's real path stops the escaped wire route
// and not the other letter case, which is a different module.
func TestGoMirror_BlockOnTheRealPathStopsTheEscapedRoute(t *testing.T) {
	env, _ := goNamesEnv(t, "github.com/Azure/x")
	for _, p := range []string{
		"/go/mirror-a/github.com/!azure/x/@v/v1.0.0.mod",
		"/go/mirror-a/github.com/!azure/x/@v/v1.0.0.zip",
		"/go/mirror-a/github.com/!azure/x/@latest",
		"/go/mirror-a/github.com/!azure/x/@v/list",
		"/go/mirror-a/github.com/!azure/x/@v/master.info",
	} {
		if rec := env.get(p); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("GET %s: status = %d, want 451 (body %q)", p, rec.Code, rec.Body.String())
		}
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("a blocked module reached the upstream %d times", env.a.hits.Load())
	}
	for _, p := range []string{
		"/go/mirror-a/github.com/azure/x/@v/v1.0.0.mod",
		"/go/mirror-a/github.com/azure/x/@latest",
	} {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200 (a different module)", p, rec.Code)
		}
	}
}

// Modules that differ only in letter case are two cached objects.
func TestGoMirror_LetterCaseSeparatesObjects(t *testing.T) {
	env := newGoMirrorEnv(t)
	for _, p := range []string{
		"/go/mirror-a/github.com/!azure/x/@v/v1.0.0.zip",
		"/go/mirror-a/github.com/azure/x/@v/v1.0.0.zip",
	} {
		if rec := env.get(p); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", p, rec.Code)
		}
	}
	if env.storage.Len() != 2 {
		t.Fatalf("store holds %d objects, want 2", env.storage.Len())
	}
	if env.a.hits.Load() != 2 {
		t.Fatalf("upstream hits = %d, want 2", env.a.hits.Load())
	}
}

// The answer to a version query moves, so it is proxied live and never
// stored; a release's .info is immutable and is cached.
func TestGoMirror_QueryInfoIsLiveAndNeverStored(t *testing.T) {
	env := newGoMirrorEnv(t)
	for i := 0; i < 2; i++ {
		rec := env.get("/go/mirror-a/example.com/m/@v/master.info")
		if rec.Code != http.StatusOK {
			t.Fatalf("master.info %d: status = %d", i, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("Content-Type = %q, want JSON", ct)
		}
	}
	if n := env.a.hits.Load(); n != 2 {
		t.Fatalf("upstream hits = %d, want 2 (every query asks the upstream)", n)
	}
	if env.storage.Len() != 0 {
		t.Fatalf("store holds %d objects, want none", env.storage.Len())
	}
	if got := env.a.sawPaths(); !slices.Equal(got, []string{"/example.com/m/@v/master.info", "/example.com/m/@v/master.info"}) {
		t.Fatalf("upstream paths = %v", got)
	}

	// A capital in the query is written in the wire spelling.
	if rec := env.get("/go/mirror-a/example.com/m/@v/!feature.info"); rec.Code != http.StatusOK {
		t.Fatalf("!feature.info: status = %d", rec.Code)
	}
	if got := env.a.sawPaths(); got[len(got)-1] != "/example.com/m/@v/!feature.info" {
		t.Fatalf("upstream paths = %v", got)
	}

	// Short and prefix versions are queries too; a pseudo-version, a tagged
	// release and a prerelease are releases.
	before := env.a.hits.Load()
	for _, v := range []string{"v1", "v1.2", "abcdef123456", "v1.0.0+meta"} {
		if rec := env.get("/go/mirror-a/example.com/m/@v/" + v + ".info"); rec.Code != http.StatusOK {
			t.Fatalf("%s.info: status = %d", v, rec.Code)
		}
	}
	if env.storage.Len() != 0 || env.a.hits.Load() != before+4 {
		t.Fatalf("queries were stored or cached: %d objects, %d hits", env.storage.Len(), env.a.hits.Load()-before)
	}
	for i := 0; i < 2; i++ {
		for _, v := range []string{"v1.0.0", "v1.0.0-RC1", "v0.0.0-20200101000000-abcdef123456", "v1.0.0+incompatible"} {
			if v == "v1.0.0-RC1" {
				v = "v1.0.0-!r!c1"
			}
			if rec := env.get("/go/mirror-a/example.com/m/@v/" + v + ".info"); rec.Code != http.StatusOK {
				t.Fatalf("%s.info: status = %d", v, rec.Code)
			}
		}
	}
	if env.storage.Len() != 4 || env.a.hits.Load() != before+8 {
		t.Fatalf("releases: %d objects, %d hits, want 4 objects and one fetch each", env.storage.Len(), env.a.hits.Load()-before-4)
	}
}

// A stale copy of a query's answer is served when the upstream is down, and
// says so.
func TestGoMirror_QueryInfoIsServedStale(t *testing.T) {
	env := newGoMirrorEnv(t)
	if rec := env.get("/go/mirror-a/example.com/m/@v/master.info"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	env.a.status.Store(http.StatusServiceUnavailable)
	rec := env.get("/go/mirror-a/example.com/m/@v/master.info")
	if rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("status = %d, stale = %q, want a stale 200", rec.Code, rec.Header().Get("X-Kurra-Stale"))
	}
	if rec := env.get("/go/mirror-a/example.com/m/@v/other.info"); rec.Code != http.StatusBadGateway {
		t.Fatalf("never fetched: status = %d, want 502", rec.Code)
	}
}

// A reserved module is refused on the query route before the upstream is
// asked.
func TestGoMirror_QueryInfoIsDeniedForAReservedModule(t *testing.T) {
	env, _ := goDenyEnv(t, "github.com/Acme/Priv")
	rec := env.get("/go/mirror-a/github.com/!acme/!priv/@v/master.info")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatalf("a reserved module reached the upstream %d times", env.a.hits.Load())
	}
}

func TestGoMirror_OverlongVersionIs404(t *testing.T) {
	env := newGoMirrorEnv(t)
	if rec := env.get("/go/mirror-a/example.com/m/@v/" + strings.Repeat("a", 300) + ".info"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if env.a.hits.Load() != 0 {
		t.Fatal("an overlong version reached the upstream")
	}
}
