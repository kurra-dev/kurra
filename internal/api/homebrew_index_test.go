package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// index publishes formula's index for version on the fake ghcr.io, with one
// bottle per body, and returns the index's tag and digest and the bottles'
// digests.
func (e *homebrewEnv) index(formula, version string, bodies ...string) (tag, digest string, bottles []string) {
	repo := homebrewpackage.Repository(formula)
	var manifests []map[string]any
	for i, b := range bodies {
		sum := sha256.Sum256([]byte(b))
		hexsum := hex.EncodeToString(sum[:])
		bottles = append(bottles, "sha256:"+hexsum)
		manifests = append(manifests, map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    "sha256:" + strings.Repeat(string(rune('a'+i)), 64),
			"size":      1,
			"annotations": map[string]string{
				"org.opencontainers.image.ref.name": version + "." + []string{"arm64_sonoma", "x86_64_linux", "arm64_tahoe"}[i],
				"sh.brew.bottle.digest":             hexsum,
			},
		})
		e.ghcr.mu.Lock()
		e.ghcr.blobs["/v2/"+repo+"/blobs/sha256:"+hexsum] = []byte(b)
		e.ghcr.mu.Unlock()
	}
	body, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"annotations": map[string]string{
			"org.opencontainers.image.title":    formula,
			"org.opencontainers.image.version":  version,
			"org.opencontainers.image.ref.name": version,
			"org.opencontainers.image.licenses": "MIT",
		},
		"manifests": manifests,
	})
	sum := sha256.Sum256(body)
	e.ghcr.mu.Lock()
	e.ghcr.blobs["/v2/"+repo+"/manifests/"+version] = body
	e.ghcr.mu.Unlock()
	return version, "sha256:" + hex.EncodeToString(sum[:]), bottles
}

func indexPath(slug, repo, tag string) string {
	return "/homebrew/" + slug + "/v2/" + repo + "/manifests/" + tag
}

func manifestHits(e *homebrewEnv, repo, tag string) int {
	return e.ghcr.count("/v2/" + repo + "/manifests/" + tag)
}

// status answers every request with code.
func status(code int) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(code)
		return true
	}
}

func TestHomebrewIndex_FetchStoreServe(t *testing.T) {
	e := newHomebrewEnv(t)
	e.bottles.formulae["homebrew/core/jq"] = "jq"
	tag, digest, bottles := e.index("jq", "1.8.2", "jq sonoma", "jq linux")
	reg := e.regs["brew"]

	rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag))
	if rec.Code != http.StatusOK || rec.Header().Get("Docker-Content-Digest") != digest ||
		rec.Header().Get("Content-Type") != "application/vnd.oci.image.index.v1+json" {
		t.Fatalf("GET = %d %v", rec.Code, rec.Header())
	}
	ix, ok := e.bottles.stored(reg.ID, "homebrew/core/jq", tag)
	if !ok || ix.Digest != digest || ix.ETag != `"`+digest+`"` || ix.VerifiedAt.IsZero() {
		t.Fatalf("stored = %+v, %v", ix, ok)
	}
	for _, b := range bottles {
		if row, ok, _ := e.bottles.Bottle(context.Background(), b); !ok || row.Formula != "jq" || row.Version != "1.8.2" || row.Source != homebrewpackage.SourceIndex {
			t.Errorf("bottle %s = %+v, %v", b, row, ok)
		}
	}
	// Its bottles are served at once.
	if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/jq", bottles[0])); rec.Code != http.StatusOK || rec.Body.String() != "jq sonoma" {
		t.Fatalf("bottle = %d", rec.Code)
	}
	if head := e.do(http.MethodHead, indexPath("brew", "homebrew/core/jq", tag)); head.Code != http.StatusOK || head.Body.Len() != 0 ||
		head.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD = %d, body %d, %v", head.Code, head.Body.Len(), head.Header())
	}
	// Within the TTL the replica does not ask again.
	if n := manifestHits(e, "homebrew/core/jq", tag); n != 1 {
		t.Errorf("upstream index requests %d, want 1", n)
	}
	// ghcr.io must be asked for an OCI index, or it answers 404.
	for _, a := range e.ghcr.accepts {
		if !strings.Contains(a, "application/vnd.oci.image.index.v1+json") {
			t.Errorf("Accept %q lacks the OCI index type", a)
		}
	}
}

func TestHomebrewIndex_RevalidatesWithTheStoredETag(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, digest, _ := e.index("jq", "1.8.2", "jq sonoma")
	reg := e.regs["brew"]
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	first, _ := e.bottles.stored(reg.ID, "homebrew/core/jq", tag)

	var sent []string
	e.ghcr.set(func(_ http.ResponseWriter, r *http.Request) bool {
		sent = append(sent, r.Header.Get("If-None-Match"))
		return false
	})
	time.Sleep(5 * time.Millisecond)
	e.replica()
	rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag))
	if rec.Code != http.StatusOK || rec.Header().Get("Docker-Content-Digest") != digest {
		t.Fatalf("revalidated GET = %d", rec.Code)
	}
	if len(sent) != 1 || sent[0] != `"`+digest+`"` {
		t.Fatalf("If-None-Match sent %q", sent)
	}
	again, _ := e.bottles.stored(reg.ID, "homebrew/core/jq", tag)
	if !again.VerifiedAt.After(first.VerifiedAt) || !again.FetchedAt.Equal(first.FetchedAt) {
		t.Errorf("a 304 moved verified_at %v → %v, fetched_at %v → %v", first.VerifiedAt, again.VerifiedAt, first.FetchedAt, again.FetchedAt)
	}

	// The tag is pushed again with a new platform: the new index is stored and
	// served.
	_, newDigest, _ := e.index("jq", "1.8.2", "jq sonoma", "jq linux")
	e.replica()
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Header().Get("Docker-Content-Digest") != newDigest {
		t.Fatalf("after a re-push = %d %s", rec.Code, rec.Header().Get("Docker-Content-Digest"))
	}
	if ix, _ := e.bottles.stored(reg.ID, "homebrew/core/jq", tag); ix.Digest != newDigest {
		t.Errorf("stored digest %s, want %s", ix.Digest, newDigest)
	}
}

// With a stored copy, every answer but a new index or a 404 serves it:
// ghcr.io's errors, a body that does not match its digest, a hang, and kurra
// refusing to ask (its backoff window, opened by the 429 before).
func TestHomebrewIndex_StoredCopyOnEveryFailure(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, digest, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	for _, tc := range []struct {
		name    string
		respond func(http.ResponseWriter, *http.Request) bool
	}{
		{"500", status(http.StatusInternalServerError)},
		{"502", status(http.StatusBadGateway)},
		{"401", status(http.StatusUnauthorized)},
		{"403", status(http.StatusForbidden)},
		{"418", status(http.StatusTeapot)},
		{"301", func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Location", "https://example.com/")
			w.WriteHeader(http.StatusMovedPermanently)
			return true
		}},
		{"a body that does not match its ETag", func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("ETag", `"`+digest+`"`)
			_, _ = w.Write([]byte(`{"schemaVersion":2}`))
			return true
		}},
		{"a 200 without an ETag", func(w http.ResponseWriter, _ *http.Request) bool {
			_, _ = w.Write([]byte(`{"schemaVersion":2}`))
			return true
		}},
		{"429", func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		}},
		{"the backoff window the 429 opened", status(http.StatusInternalServerError)},
	} {
		e.ghcr.set(tc.respond)
		e.replica()
		rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag))
		if rec.Code != http.StatusOK || rec.Header().Get("Docker-Content-Digest") != digest {
			t.Errorf("%s: = %d %q, want the stored copy", tc.name, rec.Code, rec.Body.String())
		}
	}
	before := manifestHits(e, "homebrew/core/jq", tag)
	e.replica()
	e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag))
	if manifestHits(e, "homebrew/core/jq", tag) != before {
		t.Error("kurra asked ghcr.io while its backoff window was open")
	}
}

func TestHomebrewIndex_RevalidationIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the revalidation deadline")
	}
	e := newHomebrewEnv(t)
	tag, digest, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	release := make(chan struct{})
	defer close(release)
	e.ghcr.set(func(http.ResponseWriter, *http.Request) bool {
		<-release
		return true
	})
	e.replica()
	start := time.Now()
	rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag))
	if took := time.Since(start); rec.Code != http.StatusOK || rec.Header().Get("Docker-Content-Digest") != digest || took > homebrewRevalidateTimeout+time.Second {
		t.Fatalf("hung upstream: %d after %s", rec.Code, took)
	}
}

func TestHomebrewIndex_404PassesThrough(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", "9.9.9")); rec.Code != http.StatusNotFound {
		t.Fatalf("never pushed = %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	// A tag kurra stored that ghcr.io now deletes: honoured.
	e.ghcr.set(status(http.StatusNotFound))
	e.replica()
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted tag = %d", rec.Code)
	}
}

func TestHomebrewIndex_WithoutAStoredCopy(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	e.ghcr.set(status(http.StatusInternalServerError))
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusBadGateway {
		t.Fatalf("upstream 500 = %d", rec.Code)
	}
	if _, ok := e.bottles.stored(e.regs["brew"].ID, "homebrew/core/jq", tag); ok {
		t.Error("a failed fetch stored an index")
	}
}

// A stored copy is the registry's own: another registry's request neither
// gets it nor shares its fetch.
func TestHomebrewIndex_RegistriesDoNotShare(t *testing.T) {
	e := newHomebrewEnv(t, "brew-b")
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	e.ghcr.set(status(http.StatusServiceUnavailable))
	if rec := e.do(http.MethodGet, indexPath("brew-b", "homebrew/core/jq", tag)); rec.Code == http.StatusOK {
		t.Fatal("brew-b was served brew's index")
	}
	if _, ok := e.bottles.stored(e.regs["brew-b"].ID, "homebrew/core/jq", tag); ok {
		t.Error("brew-b has a stored index it never fetched")
	}
}

// A request arriving while another registry's fetch of the same index is in
// flight does not join it: it would get that registry's stored copy.
func TestHomebrewIndex_ConcurrentRegistriesDoNotShareAFetch(t *testing.T) {
	e := newHomebrewEnv(t, "brew-b")
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	gate := make(chan struct{})
	e.ghcr.set(func(w http.ResponseWriter, _ *http.Request) bool {
		<-gate
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	e.replica()
	var wg sync.WaitGroup
	var a, b int
	wg.Go(func() { a = e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)).Code })
	time.Sleep(30 * time.Millisecond)
	wg.Go(func() { b = e.do(http.MethodGet, indexPath("brew-b", "homebrew/core/jq", tag)).Code })
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()
	if a != http.StatusOK || b == http.StatusOK {
		t.Fatalf("brew = %d (want its stored copy), brew-b = %d (want no copy)", a, b)
	}
}

func TestHomebrewIndex_OneFetchForConcurrentRequests(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	gate := make(chan struct{})
	e.ghcr.set(func(http.ResponseWriter, *http.Request) bool {
		<-gate
		return false
	})
	e.router = NewRouter(e.deps)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Go(func() { codes[i] = e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)).Code })
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("request %d = %d", i, c)
		}
	}
	if n := manifestHits(e, "homebrew/core/jq", tag); n != 1 {
		t.Errorf("%d upstream fetches for 8 concurrent requests", n)
	}
}

func TestHomebrewIndex_NameGatesBeforeAnyFetch(t *testing.T) {
	e := newHomebrewEnv(t)
	e.bottles.formulae["homebrew/core/openssl/3"] = "openssl@3"
	e.gw.Blocklist = formulaBlocklist{formula: "openssl@3"}
	tag, _, _ := e.index("openssl@3", "3.6.0_2", "openssl bottle")
	rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/openssl/3", tag))
	if rec.Code < 400 || rec.Code == http.StatusNotFound || rec.Code >= 500 {
		t.Fatalf("blocked formula = %d", rec.Code)
	}
	if e.ghcr.total() != 0 || len(e.bottles.bottles) != 0 {
		t.Fatalf("a blocked formula reached upstream (%d) or the map (%d)", e.ghcr.total(), len(e.bottles.bottles))
	}

	// A repository the formula metadata no longer names is gated under every
	// formula its path maps back to: gtkx3 could be gtk+3.
	e.gw.Blocklist = formulaBlocklist{formula: "gtk+3"}
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/gtkx3", "3.24.0")); rec.Code < 400 || rec.Code == http.StatusNotFound || rec.Code >= 500 {
		t.Fatalf("blocked candidate = %d", rec.Code)
	}
	if e.ghcr.total() != 0 {
		t.Fatal("a blocked candidate reached upstream")
	}
}

// A repository path with more x's than any formula has is a 404 before any
// gate or upstream call: every x doubles the candidate names.
func TestHomebrewIndex_CandidateCap(t *testing.T) {
	e := newHomebrewEnv(t)
	counter := &countingBlocklist{}
	e.gw.Blocklist = counter
	start := time.Now()
	rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/"+strings.Repeat("x", 200), "1.0"))
	if rec.Code != http.StatusNotFound || time.Since(start) > time.Second {
		t.Fatalf("= %d after %s", rec.Code, time.Since(start))
	}
	if counter.n != 0 || e.ghcr.total() != 0 {
		t.Errorf("%d gate checks, %d upstream requests", counter.n, e.ghcr.total())
	}
}

type countingBlocklist struct {
	mu sync.Mutex
	n  int
}

func (b *countingBlocklist) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n++
	return policy.Verdict{Decision: policy.Allow}, nil
}

func TestHomebrewIndex_VersionGatesOnTheStoredCopy(t *testing.T) {
	e := newHomebrewEnv(t)
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	// Blocked after it was stored: the stored copy is refused too.
	e.gw.Blocklist = versionBlocklist{formula: "jq", version: "1.8.2"}
	e.ghcr.set(status(http.StatusInternalServerError))
	e.replica()
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("blocked version = %d", rec.Code)
	}
}

type versionBlocklist struct{ formula, version string }

func (b versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Name == b.formula && art.Version == b.version {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked version"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func TestHomebrewIndex_TitleMustMatchTheFormula(t *testing.T) {
	e := newHomebrewEnv(t)
	e.bottles.formulae["homebrew/core/jq"] = "jq"
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	// The index at jq's repository names yq.
	e.ghcr.mu.Lock()
	body := e.ghcr.blobs["/v2/homebrew/core/jq/manifests/"+tag]
	e.ghcr.blobs["/v2/homebrew/core/jq/manifests/"+tag] = []byte(strings.Replace(string(body), `"jq"`, `"yq"`, 1))
	e.ghcr.mu.Unlock()
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusBadGateway {
		t.Fatalf("= %d", rec.Code)
	}
	if len(e.bottles.bottles) != 0 {
		t.Error("an index naming another formula added bottles to the map")
	}
}

// A 401 or 403 is answered from the stored copy, so the registry's health
// says why: the credential was refused.
func TestHomebrewIndex_CredentialRejectedIsVisible(t *testing.T) {
	e := newHomebrewEnv(t)
	tracker := health.NewMemTracker(time.Hour, time.Minute)
	e.gw.Health = tracker
	tag, _, _ := e.index("jq", "1.8.2", "jq sonoma")
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	e.ghcr.set(status(http.StatusForbidden))
	e.replica()
	if rec := e.do(http.MethodGet, indexPath("brew", "homebrew/core/jq", tag)); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	s, _ := tracker.Status(context.Background(), healthKey("t1", e.regs["brew"].ID))
	if s.Reason != cache.HealthReasonCredentialRejected || s.Failures != 1 || s.Successes != 1 {
		t.Errorf("health = %+v", s)
	}
}
