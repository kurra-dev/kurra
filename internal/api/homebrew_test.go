package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeHomebrewMap is an in-memory digest map with stored indexes, keeping a
// digest's first identity and a tag's newest fetch as the real store does.
type fakeHomebrewMap struct {
	mu          sync.Mutex
	bottles     map[string]homebrewpackage.BottleRow
	conflicted  map[string]bool
	formulae    map[string]string // repository → formula
	indexes     map[homebrewIndexKey]homebrewpackage.StoredIndex
	tags        []string
	generations map[string]homebrewpackage.Generation
	requests    map[string]time.Time
	notes       int
	lookups     atomic.Int32
}

func newFakeHomebrewMap() *fakeHomebrewMap {
	return &fakeHomebrewMap{
		bottles: map[string]homebrewpackage.BottleRow{}, conflicted: map[string]bool{},
		formulae: map[string]string{}, indexes: map[homebrewIndexKey]homebrewpackage.StoredIndex{},
		generations: map[string]homebrewpackage.Generation{}, requests: map[string]time.Time{},
	}
}

func (m *fakeHomebrewMap) NoteMetadataRequest(_ context.Context, file string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notes++
	if at.After(m.requests[file]) {
		m.requests[file] = at
	}
	return nil
}

func (m *fakeHomebrewMap) RequestedMetadata(_ context.Context, since time.Time, limit int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for f, at := range m.requests {
		if !at.Before(since) {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return m.requests[b].Compare(m.requests[a]) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *fakeHomebrewMap) Bottle(_ context.Context, digest string) (homebrewpackage.BottleRow, bool, error) {
	m.lookups.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conflicted[digest] {
		return homebrewpackage.BottleRow{}, false, homebrewpackage.ErrConflicted
	}
	r, ok := m.bottles[digest]
	return r, ok, nil
}

func (m *fakeHomebrewMap) Formula(_ context.Context, repo string) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.formulae[repo]
	return f, "", ok, nil
}

func (m *fakeHomebrewMap) BottleTags(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tags, nil
}

func (m *fakeHomebrewMap) License(_ context.Context, formula, version string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for d, row := range m.bottles {
		if row.Formula == formula && row.Version == version && row.License != "" && !m.conflicted[d] {
			return row.License, true, nil
		}
	}
	return "", false, nil
}

func (m *fakeHomebrewMap) Generation(_ context.Context, file string) (homebrewpackage.Generation, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.generations[file]
	return g, ok, nil
}

func (m *fakeHomebrewMap) PutBottles(_ context.Context, rows []homebrewpackage.BottleRow) (homebrewpackage.PutResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res homebrewpackage.PutResult
	for _, r := range rows {
		if prev, ok := m.bottles[r.Digest]; ok {
			if prev.Identity() != r.Identity() {
				res.Conflicts = append(res.Conflicts, homebrewpackage.Conflict{Digest: r.Digest, Existing: prev.Identity(), Attempted: r.Identity()})
			}
			continue
		}
		m.bottles[r.Digest] = r
		res.Inserted++
	}
	return res, nil
}

func (m *fakeHomebrewMap) StoredIndex(_ context.Context, registryID, repo, tag string) (homebrewpackage.StoredIndex, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ix, ok := m.indexes[homebrewIndexKey{registryID, repo, tag}]
	return ix, ok, nil
}

func (m *fakeHomebrewMap) PutIndex(_ context.Context, _, registryID, repo, tag string, ix homebrewpackage.StoredIndex) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := homebrewIndexKey{registryID, repo, tag}
	if prev, ok := m.indexes[k]; ok && prev.FetchedAt.After(ix.FetchedAt) {
		return nil
	}
	m.indexes[k] = ix
	return nil
}

func (m *fakeHomebrewMap) VerifyIndex(_ context.Context, registryID, repo, tag, digest string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := homebrewIndexKey{registryID, repo, tag}
	if ix, ok := m.indexes[k]; ok && ix.Digest == digest && ix.VerifiedAt.Before(at) {
		ix.VerifiedAt = at
		m.indexes[k] = ix
	}
	return nil
}

func (m *fakeHomebrewMap) stored(registryID, repo, tag string) (homebrewpackage.StoredIndex, bool) {
	ix, ok, _ := m.StoredIndex(context.Background(), registryID, repo, tag)
	return ix, ok
}

func (m *fakeHomebrewMap) put(r homebrewpackage.BottleRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bottles[r.Digest] = r
}

// fakeGHCR serves blobs by digest and bottle indexes by tag from what it
// holds, counting requests. An index carries its digest as its ETag and
// answers a matching If-None-Match with 304, as ghcr.io does. respond, when
// set, answers instead.
type fakeGHCR struct {
	srv     *httptest.Server
	mu      sync.Mutex
	blobs   map[string][]byte // path → body
	hits    map[string]int
	respond func(w http.ResponseWriter, r *http.Request) bool
	accepts []string
}

func newFakeGHCR(t *testing.T) *fakeGHCR {
	g := &fakeGHCR{blobs: map[string][]byte{}, hits: map[string]int{}}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.hits[r.URL.Path]++
		body, ok := g.blobs[r.URL.Path]
		respond := g.respond
		if strings.Contains(r.URL.Path, "/manifests/") {
			g.accepts = append(g.accepts, r.Header.Get("Accept"))
		}
		g.mu.Unlock()
		if respond != nil && respond(w, r) {
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.Contains(r.URL.Path, "/manifests/") {
			sum := sha256.Sum256(body)
			etag := `"sha256:` + hex.EncodeToString(sum[:]) + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGHCR) set(fn func(w http.ResponseWriter, r *http.Request) bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.respond = fn
}

func (g *fakeGHCR) count(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[path]
}

func (g *fakeGHCR) total() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, c := range g.hits {
		n += c
	}
	return n
}

type recordedCatalog struct {
	mu   sync.Mutex
	rows map[string]registry.Artifact // storage key → artifact
}

func (r *recordedCatalog) RecordCache(_ context.Context, _, key string, art registry.Artifact, _ int64, _, _, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows[key] = art
	return nil
}

func (r *recordedCatalog) RecordAccess(context.Context, string) error { return nil }

type formulaBlocklist struct{ formula string }

func (b formulaBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Ecosystem == "homebrew" && art.Name == b.formula {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked by an administrator"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

type homebrewEnv struct {
	deps    Deps
	router  http.Handler
	gw      *cache.Gateway
	storage *memstore.Store
	catalog *recordedCatalog
	ghcr    *fakeGHCR
	bottles *fakeHomebrewMap
	regs    map[string]registries.Registry
}

const homebrewTestToken = "kurra_test"

func newHomebrewEnv(t *testing.T, slugs ...string) *homebrewEnv {
	t.Helper()
	ghcr := newFakeGHCR(t)
	prev := homebrewUpstream
	homebrewUpstream = func(Deps) *ociregistry.Adapter {
		a := ociregistry.New("homebrew", strings.TrimPrefix(ghcr.srv.URL, "http://"))
		a.Scheme, a.Client = "http", ghcr.srv.Client()
		return a
	}
	prevWait := homebrewBottleWait
	homebrewBottleWait.steps, homebrewBottleWait.total = []time.Duration{5 * time.Millisecond}, 30*time.Millisecond
	t.Cleanup(func() { homebrewUpstream, homebrewBottleWait = prev, prevWait })

	store := newFakeRegistryStore()
	env := &homebrewEnv{
		storage: memstore.New(), catalog: &recordedCatalog{rows: map[string]registry.Artifact{}}, ghcr: ghcr,
		bottles: newFakeHomebrewMap(),
		regs:    map[string]registries.Registry{},
	}
	for _, slug := range append([]string{"brew"}, slugs...) {
		reg, err := store.Create(context.Background(), registries.Registry{
			TenantID: "t1", Ecosystem: ecosystem.Homebrew, Kind: registries.KindMirror, Slug: slug, DisplayName: slug,
			UpstreamURL: "https://ghcr.io",
		})
		if err != nil {
			t.Fatal(err)
		}
		env.regs[slug] = reg
	}
	env.gw = cache.New(storagetest.Shared{Store: env.storage})
	env.gw.Catalog = env.catalog
	env.deps = Deps{
		Gateway: env.gw,
		Tokens: &fakeOCITokenStore{
			validToken: homebrewTestToken,
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
		HomebrewMap:          env.bottles,
	}
	return env
}

func (e *homebrewEnv) do(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+homebrewTestToken)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	if e.router == nil {
		e.router = NewRouter(e.deps)
	}
	e.router.ServeHTTP(rec, req)
	return rec
}

// replica starts serving from a new router, as another replica would: none of
// the last one's in-memory state carries over.
func (e *homebrewEnv) replica() { e.router = NewRouter(e.deps) }

// bottle adds a bottle of formula to the fake ghcr.io and the map, and returns
// its digest.
func (e *homebrewEnv) bottle(formula, version, body string) string {
	sum := sha256.Sum256([]byte(body))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	repo := homebrewpackage.Repository(formula)
	e.ghcr.mu.Lock()
	e.ghcr.blobs["/v2/"+repo+"/blobs/"+digest] = []byte(body)
	e.ghcr.mu.Unlock()
	e.bottles.put(homebrewpackage.BottleRow{Digest: digest, Repository: repo, Formula: formula, Version: version, License: "Apache-2.0",
		Tags: []string{"arm64_sequoia", "arm64_sonoma"}})
	return digest
}

func blobPath(slug, repo, digest string) string {
	return "/homebrew/" + slug + "/v2/" + repo + "/blobs/" + digest
}

// The identity split, through the real gateway: the bottle is fetched from
// the repository, stored under a key without its version, catalogued and gated
// as the formula, and served from storage after.
func TestHomebrewBottle_IdentitySplit(t *testing.T) {
	e := newHomebrewEnv(t)
	const body = "openssl bottle bytes"
	digest := e.bottle("openssl@3", "3.6.0_2", body)
	repo := "homebrew/core/openssl/3"

	rec := e.do(http.MethodGet, blobPath("brew", repo, digest))
	if rec.Code != http.StatusOK || rec.Body.String() != body {
		t.Fatalf("GET = %d %q", rec.Code, rec.Body.String())
	}
	upstream := "/v2/" + repo + "/blobs/" + digest
	if e.ghcr.count(upstream) != 1 || e.ghcr.total() != 1 {
		t.Fatalf("upstream saw %v, want one request for %s", e.ghcr.hits, upstream)
	}

	reg := e.regs["brew"]
	wantKey := reg.ID + "/" + registry.Artifact{Ecosystem: "homebrew", UpstreamID: reg.ID, Name: "openssl@3", Path: "blobs/" + digest}.CacheKey()
	if !strings.HasPrefix(wantKey, registries.StoragePrefix(reg.ID)) {
		t.Fatalf("%s is outside the registry's prefix, so purging it would miss the bottle", wantKey)
	}
	if ok, _ := e.storage.Exists(context.Background(), wantKey); !ok || e.storage.Len() != 1 {
		t.Fatalf("storage has %d objects; want one at %s", e.storage.Len(), wantKey)
	}
	if strings.Contains(wantKey, "3.6.0_2") {
		t.Errorf("storage key %s carries the version", wantKey)
	}
	art, ok := e.catalog.rows[wantKey]
	if !ok {
		t.Fatalf("no catalog row at %s: %v", wantKey, e.catalog.rows)
	}
	if art.Ecosystem != "homebrew" || art.Name != "openssl@3" || art.Version != "3.6.0_2" || art.RegistryID != reg.ID || art.CatalogLicense != "Apache-2.0" {
		t.Errorf("catalog row = %+v", art)
	}
	// The console shows one row per platform under the version.
	if art.Platform != "arm64_sequoia, arm64_sonoma" {
		t.Errorf("catalog platform = %q, want the bottle's tags", art.Platform)
	}

	rec = e.do(http.MethodGet, blobPath("brew", repo, digest))
	if rec.Code != http.StatusOK || rec.Body.String() != body || e.ghcr.total() != 1 {
		t.Fatalf("second GET = %d, upstream requests %d; want a hit", rec.Code, e.ghcr.total())
	}
	if head := e.do(http.MethodHead, blobPath("brew", repo, digest)); head.Code != http.StatusOK ||
		head.Header().Get("Docker-Content-Digest") != digest || head.Header().Get("Content-Length") != "20" {
		t.Errorf("HEAD = %d %v", head.Code, head.Header())
	}
}

func TestHomebrewBottle_BadBytesAreNeverStored(t *testing.T) {
	e := newHomebrewEnv(t)
	digest := e.bottle("jq", "1.8.2", "the real bottle")
	repo := "homebrew/core/jq"
	e.ghcr.blobs["/v2/"+repo+"/blobs/"+digest] = []byte("tampered bytes")

	rec := e.do(http.MethodGet, blobPath("brew", repo, digest))
	if rec.Code == http.StatusOK && rec.Body.String() == "tampered bytes" {
		t.Fatal("tampered bytes were served whole")
	}
	if e.storage.Len() != 0 {
		t.Fatalf("storage holds %d objects after a digest mismatch", e.storage.Len())
	}
	if len(e.catalog.rows) != 0 {
		t.Errorf("a refused bottle was catalogued: %v", e.catalog.rows)
	}
}

func TestHomebrewBottle_EachRegistryHasItsOwnCopy(t *testing.T) {
	e := newHomebrewEnv(t, "brew-b")
	digest := e.bottle("jq", "1.8.2", "jq bottle")
	repo := "homebrew/core/jq"
	for _, slug := range []string{"brew", "brew-b"} {
		if rec := e.do(http.MethodGet, blobPath(slug, repo, digest)); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", slug, rec.Code)
		}
	}
	if e.storage.Len() != 2 || e.ghcr.total() != 2 {
		t.Fatalf("storage %d objects, upstream %d requests; want one each per registry", e.storage.Len(), e.ghcr.total())
	}
	for _, slug := range []string{"brew", "brew-b"} {
		id := e.regs[slug].ID
		key := id + "/" + registry.Artifact{Ecosystem: "homebrew", UpstreamID: id, Name: "jq", Path: "blobs/" + digest}.CacheKey()
		if ok, _ := e.storage.Exists(context.Background(), key); !ok {
			t.Errorf("%s has no copy at %s", slug, key)
		}
	}
}

func TestHomebrewBottle_GatesUnderTheFormula(t *testing.T) {
	e := newHomebrewEnv(t)
	e.gw.Blocklist = formulaBlocklist{formula: "openssl@3"}
	digest := e.bottle("openssl@3", "3.6.0_2", "openssl bottle")
	other := e.bottle("jq", "1.8.2", "jq bottle")

	rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/openssl/3", digest))
	if rec.Code < 400 || rec.Code >= 500 || rec.Code == http.StatusNotFound {
		t.Fatalf("blocked formula: %d %q", rec.Code, rec.Body.String())
	}
	if e.ghcr.total() != 0 || e.storage.Len() != 0 {
		t.Fatalf("a blocked formula reached upstream (%d) or storage (%d)", e.ghcr.total(), e.storage.Len())
	}
	if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/jq", other)); rec.Code != http.StatusOK {
		t.Fatalf("an unblocked formula: %d", rec.Code)
	}
}

// bottleVersionBlocklist refuses one formula version, as an advisory verdict
// does, and records what each check was shown.
type bottleVersionBlocklist struct {
	formula, version string
	mu               sync.Mutex
	seen             []registry.Artifact
}

func (b *bottleVersionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	b.seen = append(b.seen, art)
	b.mu.Unlock()
	if art.Ecosystem == "homebrew" && art.Name == b.formula && art.Version == b.version {
		return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateAdvisory}, Reasons: []string{"affected by BREW-openssl@3-1"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// The verdicts kept per version (advisories, a version-scoped override) and
// the license policy are shown the bottle's version and license.
func TestHomebrewBottle_GatesUnderTheVersionAndLicense(t *testing.T) {
	e := newHomebrewEnv(t)
	blocklist := &bottleVersionBlocklist{formula: "openssl@3", version: "3.6.0_1"}
	e.gw.Blocklist = blocklist
	old := e.bottle("openssl@3", "3.6.0_1", "old openssl bottle")
	current := e.bottle("openssl@3", "3.6.0_2", "openssl bottle")

	rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/openssl/3", old))
	if rec.Code < 400 || rec.Code >= 500 || rec.Code == http.StatusNotFound {
		t.Fatalf("the affected version: %d %q", rec.Code, rec.Body.String())
	}
	if e.ghcr.total() != 0 || e.storage.Len() != 0 {
		t.Fatalf("a refused version reached upstream (%d) or storage (%d)", e.ghcr.total(), e.storage.Len())
	}
	if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/openssl/3", current)); rec.Code != http.StatusOK {
		t.Fatalf("the fixed version: %d %q", rec.Code, rec.Body.String())
	}
	blocklist.mu.Lock()
	defer blocklist.mu.Unlock()
	var versioned bool
	for _, art := range blocklist.seen {
		if art.Version == "" {
			continue
		}
		versioned = true
		if art.CatalogLicense != "Apache-2.0" {
			t.Errorf("a check of %s %s was not shown the license: %+v", art.Name, art.Version, art)
		}
	}
	if !versioned {
		t.Fatalf("no check was shown a version: %+v", blocklist.seen)
	}
}

func TestHomebrewBottle_Lookups(t *testing.T) {
	e := newHomebrewEnv(t)
	digest := e.bottle("jq", "1.8.2", "jq bottle")
	unknown := "sha256:" + strings.Repeat("0", 64)

	t.Run("an unknown digest is a 503 after the wait", func(t *testing.T) {
		before := e.bottles.lookups.Load()
		rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/jq", unknown))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != homebrewRetryAfter {
			t.Fatalf("= %d %v", rec.Code, rec.Header())
		}
		if n := e.bottles.lookups.Load() - before; n < 2 {
			t.Errorf("looked up %d times; want it polled", n)
		}
		if e.ghcr.total() != 0 {
			t.Error("an unknown digest reached upstream")
		}
	})
	t.Run("a digest that appears during the wait is served", func(t *testing.T) {
		late := "sha256:" + hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte("late")); return s[:] }())
		e.ghcr.mu.Lock()
		e.ghcr.blobs["/v2/homebrew/core/jq/blobs/"+late] = []byte("late")
		e.ghcr.mu.Unlock()
		time.AfterFunc(10*time.Millisecond, func() {
			e.bottles.put(homebrewpackage.BottleRow{Digest: late, Repository: "homebrew/core/jq", Formula: "jq", Version: "1.8.2"})
		})
		if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/jq", late)); rec.Code != http.StatusOK {
			t.Fatalf("= %d %q", rec.Code, rec.Body.String())
		}
	})
	t.Run("a digest of another repository is a 404", func(t *testing.T) {
		if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/yq", digest)); rec.Code != http.StatusNotFound {
			t.Fatalf("= %d", rec.Code)
		}
	})
	t.Run("a conflicted digest is refused", func(t *testing.T) {
		e.bottles.conflicted[digest] = true
		defer delete(e.bottles.conflicted, digest)
		if rec := e.do(http.MethodGet, blobPath("brew", "homebrew/core/jq", digest)); rec.Code != http.StatusForbidden {
			t.Fatalf("= %d", rec.Code)
		}
	})
}

// Only the bottle, the index and the probe are served; any other shape is a
// 404 before the map or the upstream is asked.
func TestHomebrewRoute_Surface(t *testing.T) {
	e := newHomebrewEnv(t)
	digest := e.bottle("jq", "1.8.2", "jq bottle")
	for _, path := range []string{
		"/homebrew/brew/v2/homebrew/core/jq/manifests/" + digest,
		"/homebrew/brew/v2/homebrew/core/jq/tags/list",
		"/homebrew/brew/v2/homebrew/core/jq/referrers/" + digest,
		"/homebrew/brew/v2/homebrew/core/jq/blobs/sha256:abc",
		"/homebrew/brew/v2/homebrew/core/jq/blobs/sha512:" + strings.Repeat("0", 128),
		"/homebrew/brew/v2/library/alpine/blobs/" + digest,
		"/homebrew/brew/v2/homebrew/cask/jq/blobs/" + digest,
		"/homebrew/brew/v2/homebrew/core//blobs/" + digest,
		"/homebrew/brew/v2/homebrew/core/" + strings.Repeat("x", 300) + "/blobs/" + digest,
		"/homebrew/brew/jq",
	} {
		if rec := e.do(http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
	if n := e.bottles.lookups.Load(); n != 0 || e.ghcr.total() != 0 {
		t.Errorf("unserved paths made %d lookups and %d upstream requests", n, e.ghcr.total())
	}
	for _, path := range []string{"/homebrew/brew/v2/", "/homebrew/brew/v2"} {
		if rec := e.do(http.MethodGet, path); rec.Code != http.StatusOK {
			t.Errorf("probe %s = %d", path, rec.Code)
		}
	}
	if rec := e.do(http.MethodPut, blobPath("brew", "homebrew/core/jq", digest)); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, blobPath("nope", "homebrew/core/jq", digest)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown registry = %d", rec.Code)
	}
}

func TestHomebrewRoute_Auth(t *testing.T) {
	e := newHomebrewEnv(t)
	digest := e.bottle("jq", "1.8.2", "jq bottle")
	path := blobPath("brew", "homebrew/core/jq", digest)

	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != homebrewChallenge {
		t.Fatalf("no token = %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	// netrc sends the token as a Basic password.
	req = httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("x", homebrewTestToken)
	rec = httptest.NewRecorder()
	NewRouter(e.deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("netrc = %d", rec.Code)
	}
	if e.ghcr.total() != 1 {
		t.Errorf("upstream requests %d", e.ghcr.total())
	}
}
