package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/homebrewpackage"
)

// fakeSigned is a metadata file the test's verifier accepts: the real
// verifier is tested against Homebrew's own files.
func fakeSigned(payload string) []byte {
	b, _ := json.Marshal(map[string]string{"payload": payload, "sig": "ok"})
	return b
}

func fakeVerify(body []byte) ([]byte, error) {
	var f struct{ Payload, Sig string }
	if err := json.Unmarshal(body, &f); err != nil || f.Sig != "ok" {
		return nil, homebrewpackage.ErrSignature
	}
	return []byte(f.Payload), nil
}

func packagesPayload(generatedAt int64, marker string) string {
	return fmt.Sprintf(`{"metadata":{"generated_at":%d},"formulae":{"%s":{}}}`, generatedAt, marker)
}

// fakeBrewAPI is formulae.brew.sh: files by path, with an ETag of their own
// and Last-Modified, a 304 for a matching If-None-Match.
type fakeBrewAPI struct {
	srv      *httptest.Server
	mu       sync.Mutex
	files    map[string][]byte
	modified map[string]time.Time
	fail     int
	hits     atomic.Int32
	gate     chan struct{}
}

func newFakeBrewAPI(t *testing.T) *fakeBrewAPI {
	a := &fakeBrewAPI{files: map[string][]byte{}, modified: map[string]time.Time{}}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		a.mu.Lock()
		body, ok := a.files[r.URL.Path]
		mod := a.modified[r.URL.Path]
		fail, gate := a.fail, a.gate
		a.mu.Unlock()
		if gate != nil {
			<-gate
		}
		if fail != 0 {
			w.WriteHeader(fail)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		etag := fmt.Sprintf(`W/"%x"`, sha256.Sum256(body))
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		if !mod.IsZero() {
			w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *fakeBrewAPI) put(file string, body []byte, mod time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.files["/api/"+file] = body
	a.modified["/api/"+file] = mod
}

func (a *fakeBrewAPI) set(fn func(a *fakeBrewAPI)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fn(a)
}

type metadataEnv struct {
	*homebrewEnv
	api   *fakeBrewAPI
	clock time.Time
	mu    sync.Mutex
}

func newMetadataEnv(t *testing.T, budget int64, rate, burst float64) *metadataEnv {
	t.Helper()
	e := &metadataEnv{homebrewEnv: newHomebrewEnv(t), api: newFakeBrewAPI(t), clock: time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)}
	prevClock, prevVerify := homebrewMetadataClock, homebrewMetadataVerify
	homebrewMetadataClock = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.clock }
	homebrewMetadataVerify = fakeVerify
	t.Cleanup(func() { homebrewMetadataClock, homebrewMetadataVerify = prevClock, prevVerify })
	e.bottles.tags = []string{"arm64_tahoe", "x86_64_linux"}
	e.deps.HomebrewMetadata = &HomebrewMetadataOptions{
		Client:      &homebrewpackage.MetadataClient{HTTP: e.api.srv.Client(), BaseURL: e.api.srv.URL + "/api/"},
		Dir:         t.TempDir() + "/meta",
		BudgetBytes: budget, Rate: rate, Burst: burst,
	}
	e.router = nil
	return e
}

func (e *metadataEnv) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clock = e.clock.Add(d)
}

// get requests a metadata file without credentials.
func (e *metadataEnv) get(file string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/homebrew/api/"+file, nil)
	req.RemoteAddr = "192.0.2.10:1234"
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

const tahoe = "internal/packages.arm64_tahoe.jws.json"

func TestHomebrewMetadata_ServesSignedFilesWithoutCredentials(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	body := fakeSigned(packagesPayload(1793888870, "jq"))
	e.api.put(tahoe, body, e.clock.Add(-time.Hour))

	rec := e.get(tahoe)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("GET = %d %q", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if len(etag) != len(`"sha256:"`)+64 || rec.Header().Get("Vary") != "Accept-Encoding" || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", rec.Header())
	}
	gz := e.get(tahoe, "Accept-Encoding", "gzip")
	if gz.Code != http.StatusOK || gz.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(gunzip(t, gz.Body.Bytes()), body) {
		t.Fatalf("gzip GET = %d %v", gz.Code, gz.Header())
	}
	if gz.Header().Get("ETag") == etag {
		t.Error("the gzip body has the identity body's ETag")
	}
	if rec := e.get(tahoe, "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match = %d", rec.Code)
	}
	if rec := e.get(tahoe, "Accept-Encoding", "gzip", "If-None-Match", gz.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Errorf("gzip If-None-Match = %d", rec.Code)
	}
	if rec := e.get(tahoe, "Accept-Encoding", "gzip", "Range", "bytes=0-9"); rec.Code != http.StatusPartialContent ||
		rec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rec.Body.Bytes(), body[:10]) {
		t.Errorf("Range = %d %v", rec.Code, rec.Header())
	}
	if n := e.api.hits.Load(); n != 1 {
		t.Errorf("formulae.brew.sh asked %d times, want once", n)
	}
	// The bottle route beside it still needs a token.
	req := httptest.NewRequest(http.MethodGet, "/homebrew/brew/v2/", nil)
	r := httptest.NewRecorder()
	e.router.ServeHTTP(r, req)
	if r.Code != http.StatusUnauthorized {
		t.Errorf("/homebrew/brew/v2/ without a token = %d", r.Code)
	}
}

func TestHomebrewMetadata_OnlyKnownFiles(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	for _, file := range []string{
		"internal/packages.made_up_os.jws.json", "internal/executables.txt", "../../etc/passwd",
		"internal/packages.arm64_tahoe.json", "formula.json", "internal/packages..jws.json", "",
	} {
		if rec := e.get(file); rec.Code != http.StatusNotFound {
			t.Errorf("%q = %d, want 404", file, rec.Code)
		}
	}
	if n := e.api.hits.Load(); n != 0 {
		t.Errorf("unknown files made %d upstream requests", n)
	}
	// A 404 from formulae.brew.sh is passed on and remembered.
	for range 3 {
		if rec := e.get("internal/v3/homebrew-core.jws.json"); rec.Code != http.StatusNotFound {
			t.Fatalf("v3 = %d", rec.Code)
		}
	}
	if n := e.api.hits.Load(); n != 1 {
		t.Errorf("a missing file was asked for %d times", n)
	}
}

// A deployment asked for a tagged file before its first seed serves it soon
// after the seed, not once the known tags expire.
func TestHomebrewMetadata_TagsAppearAfterTheFirstSeed(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock.Add(-time.Hour))
	e.bottles.mu.Lock()
	e.bottles.tags = nil
	e.bottles.mu.Unlock()
	if rec := e.get(tahoe); rec.Code != http.StatusNotFound || e.api.hits.Load() != 0 {
		t.Fatalf("before the seed = %d after %d upstream requests, want 404 and none", rec.Code, e.api.hits.Load())
	}
	e.bottles.mu.Lock()
	e.bottles.tags = []string{"arm64_tahoe"}
	e.bottles.mu.Unlock()
	e.advance(homebrewMetadataNoTagsTTL)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatalf("after the seed = %d, want 200", rec.Code)
	}
	// Known tags are read again only when they expire.
	e.bottles.mu.Lock()
	e.bottles.tags = []string{"arm64_tahoe", "x86_64_linux"}
	e.bottles.mu.Unlock()
	e.advance(homebrewMetadataNoTagsTTL)
	if rec := e.get("internal/packages.x86_64_linux.jws.json"); rec.Code != http.StatusNotFound {
		t.Errorf("a tag known for less than the TTL = %d, want 404", rec.Code)
	}
}

// A copy held is served whenever formulae.brew.sh cannot give a newer
// generation: errors, a file that fails verification, an older generation.
func TestHomebrewMetadata_NeverStepsBack(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	current := fakeSigned(packagesPayload(1793888870, "current"))
	e.api.put(tahoe, current, e.clock)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	for _, tc := range []struct {
		name string
		set  func(a *fakeBrewAPI)
	}{
		{"500", func(a *fakeBrewAPI) { a.fail = http.StatusInternalServerError }},
		{"an older generation", func(a *fakeBrewAPI) {
			a.fail = 0
			a.files["/api/"+tahoe] = fakeSigned(packagesPayload(1793888870-86400, "older"))
		}},
		{"a bad signature", func(a *fakeBrewAPI) {
			b, _ := json.Marshal(map[string]string{"payload": packagesPayload(1793888870+60, "forged"), "sig": "bad"})
			a.files["/api/"+tahoe] = b
		}},
		{"no generation time", func(a *fakeBrewAPI) { a.files["/api/"+tahoe] = fakeSigned(`{"formulae":{}}`) }},
	} {
		e.api.set(tc.set)
		e.advance(2 * homebrewMetadataTTL)
		if rec := e.get(tahoe); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), current) {
			t.Errorf("%s: = %d %q, want the copy held", tc.name, rec.Code, rec.Body.String())
		}
	}
	// A newer generation replaces it.
	newer := fakeSigned(packagesPayload(1793888870+3600, "newer"))
	e.api.set(func(a *fakeBrewAPI) { a.files["/api/"+tahoe] = newer })
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(tahoe); !bytes.Equal(rec.Body.Bytes(), newer) {
		t.Fatalf("newer generation not served: %q", rec.Body.String())
	}
}

// A replica with nothing held serves nothing older than the generation the
// seed job published, whatever formulae.brew.sh's origin sends it.
func TestHomebrewMetadata_PublishedFloor(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	published := time.Unix(1793888870, 0).UTC()
	e.bottles.generations[homebrewpackage.PackagesGeneration] = homebrewpackage.Generation{ContentDigest: "sha256:x", LastModified: published}
	e.api.put(tahoe, fakeSigned(packagesPayload(published.Add(-3*time.Hour).Unix(), "old run")), e.clock)
	if rec := e.get(tahoe); rec.Code != http.StatusBadGateway {
		t.Fatalf("an older run with nothing held = %d, want 502", rec.Code)
	}
	// Another platform's file of the same run is a little earlier: served.
	e.api.put(tahoe, fakeSigned(packagesPayload(published.Add(-time.Minute).Unix(), "same run")), e.clock)
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatalf("the same run = %d", rec.Code)
	}
}

func TestHomebrewMetadata_LegacyFilesOrderedByLastModified(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	file := "cask.jws.json"
	first := fakeSigned(`["first"]`)
	e.api.put(file, first, e.clock.Add(-time.Hour))
	if rec := e.get(file); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	// An origin a day behind is not served.
	e.api.put(file, fakeSigned(`["stale"]`), e.clock.Add(-25*time.Hour))
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(file); !bytes.Equal(rec.Body.Bytes(), first) {
		t.Fatalf("a stale origin was served: %q", rec.Body.String())
	}
	if rec := e.get(file, "If-Modified-Since", e.clock.Add(-time.Hour).Format(http.TimeFormat)); rec.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since = %d", rec.Code)
	}
}

func TestHomebrewMetadata_RevalidatesConditionally(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	e.get(tahoe)
	e.get(tahoe)
	if n := e.api.hits.Load(); n != 1 {
		t.Fatalf("within the TTL: %d upstream requests", n)
	}
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if n := e.api.hits.Load(); n != 2 {
		t.Fatalf("after the TTL: %d upstream requests", n)
	}
}

func TestHomebrewMetadata_WithoutACopyAFailureIs502(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.set(func(a *fakeBrewAPI) { a.fail = http.StatusServiceUnavailable })
	if rec := e.get(tahoe); rec.Code != http.StatusBadGateway {
		t.Fatalf("= %d", rec.Code)
	}
}

func TestHomebrewMetadata_OneFetchForConcurrentRequests(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	gate := make(chan struct{})
	e.api.set(func(a *fakeBrewAPI) { a.gate = gate })
	e.router = NewRouter(e.deps)
	var wg sync.WaitGroup
	codes := make([]int, 10)
	for i := range codes {
		wg.Go(func() { codes[i] = e.get(tahoe).Code })
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("request %d = %d", i, c)
		}
	}
	if n := e.api.hits.Load(); n != 1 {
		t.Errorf("%d upstream requests for 10 concurrent ones", n)
	}
}

// A slow formulae.brew.sh does not hold a client past homebrewMetadataHeldWait
// when a copy is held: brew would give up and read formulae.brew.sh itself.
// The refresh goes on, and the next request gets what it found.
func TestHomebrewMetadata_ASlowRefreshServesTheCopyHeld(t *testing.T) {
	prev := homebrewMetadataHeldWait
	homebrewMetadataHeldWait = 50 * time.Millisecond
	t.Cleanup(func() { homebrewMetadataHeldWait = prev })
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	first := fakeSigned(packagesPayload(1793888870, "jq"))
	e.api.put(tahoe, first, e.clock)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}

	newer := fakeSigned(packagesPayload(1793888990, "jq"))
	e.api.put(tahoe, newer, e.clock)
	gate := make(chan struct{})
	e.api.set(func(a *fakeBrewAPI) { a.gate = gate })
	e.advance(homebrewMetadataTTL)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.get(tahoe) }()
	select {
	case rec := <-done:
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), first) {
			t.Fatalf("while formulae.brew.sh is slow = %d %q, want the copy held", rec.Code, rec.Body.String())
		}
	case <-time.After(time.Second):
		close(gate)
		t.Fatal("a request waited on a slow formulae.brew.sh with a copy held")
	}
	close(gate)
	var got []byte
	for range 100 {
		if got = e.get(tahoe).Body.Bytes(); bytes.Equal(got, newer) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the refresh never landed: %q", got)
}

// A copy held below the published generation is never served, a slow
// formulae.brew.sh or not: the request waits for what the refresh finds.
func TestHomebrewMetadata_ASlowRefreshNeverServesACopyBelowTheFloor(t *testing.T) {
	prev := homebrewMetadataHeldWait
	homebrewMetadataHeldWait = 50 * time.Millisecond
	t.Cleanup(func() { homebrewMetadataHeldWait = prev })
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	old := time.Unix(1793888870, 0).UTC()
	e.api.put(tahoe, fakeSigned(packagesPayload(old.Unix(), "jq")), e.clock)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	// The seed job publishes a run two hours later; the copy held is below it.
	e.bottles.mu.Lock()
	e.bottles.generations[homebrewpackage.PackagesGeneration] = homebrewpackage.Generation{ContentDigest: "sha256:x", LastModified: old.Add(2 * time.Hour)}
	e.bottles.mu.Unlock()
	newer := fakeSigned(packagesPayload(old.Add(2*time.Hour).Unix(), "jq"))
	e.api.put(tahoe, newer, e.clock)
	gate := make(chan struct{})
	e.api.set(func(a *fakeBrewAPI) { a.gate = gate })
	e.advance(homebrewMetadataTTL)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.get(tahoe) }()
	select {
	case rec := <-done:
		close(gate)
		t.Fatalf("a copy below the floor was answered while formulae.brew.sh was slow: %d", rec.Code)
	case <-time.After(10 * homebrewMetadataHeldWait):
	}
	close(gate)
	if rec := <-done; rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), newer) {
		t.Fatalf("after the refresh = %d, want the new run", rec.Code)
	}
}

// A tagged file served is recorded as asked for, at most once an hour per
// file on a replica whatever the traffic; other files are not recorded.
func TestHomebrewMetadata_NotesTaggedRequests(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	e.api.put(homebrewpackage.FormulaFile, fakeSigned(`{"formulae":[]}`), e.clock)
	for range 5 {
		if rec := e.get(tahoe); rec.Code != http.StatusOK {
			t.Fatal(rec.Code)
		}
	}
	_ = e.get(homebrewpackage.FormulaFile)
	_ = e.get("internal/packages.made_up_os.jws.json")
	e.bottles.mu.Lock()
	notes, at := e.bottles.notes, e.bottles.requests[tahoe]
	_, untagged := e.bottles.requests[homebrewpackage.FormulaFile]
	e.bottles.mu.Unlock()
	if notes != 1 || !at.Equal(e.clock) || untagged {
		t.Fatalf("after 5 requests: %d notes at %v, untagged recorded %v; want 1 note", notes, at, untagged)
	}
	e.advance(homebrewMetadataNoteInterval)
	_ = e.get(tahoe)
	e.bottles.mu.Lock()
	notes = e.bottles.notes
	e.bottles.mu.Unlock()
	if notes != 2 {
		t.Errorf("an hour later: %d notes, want 2", notes)
	}
}

// A prefetch pass fetches the files of every platform and the tagged files
// asked for lately that the replica does not hold, and nothing while no
// homebrew registry exists.
func TestHomebrewMetadata_Prefetch(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	for _, f := range homebrewpackage.AlwaysPrefetched {
		e.api.put(f, fakeSigned(`{"formulae":[]}`), e.clock)
	}
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	h, err := newHomebrewMetadata(e.deps, *e.deps.HomebrewMetadata)
	if err != nil {
		t.Fatal(err)
	}
	held := func(file string) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.files[file] != nil
	}

	e.bottles.mu.Lock()
	tags := e.bottles.tags
	e.bottles.tags = nil
	e.bottles.mu.Unlock()
	if h.prefetchOnce(context.Background()) || e.api.hits.Load() != 0 {
		t.Fatalf("with no homebrew registry: %d fetches", e.api.hits.Load())
	}

	e.bottles.mu.Lock()
	e.bottles.tags = tags
	e.bottles.requests[tahoe] = e.clock.Add(-time.Hour)
	// Asked for too long ago, and for a platform nothing has bottles for.
	e.bottles.requests["internal/packages.x86_64_linux.jws.json"] = e.clock.Add(-homebrewMetadataRequestedFor - time.Hour)
	e.bottles.requests["internal/packages.made_up_os.jws.json"] = e.clock
	e.bottles.mu.Unlock()
	if !h.prefetchOnce(context.Background()) {
		t.Fatal("a pass with a homebrew registry did nothing")
	}
	for _, f := range append(slices.Clone(homebrewpackage.AlwaysPrefetched), tahoe) {
		if !held(f) {
			t.Errorf("%s was not prefetched", f)
		}
	}
	if held("internal/packages.x86_64_linux.jws.json") || held("internal/packages.made_up_os.jws.json") {
		t.Error("a file asked for too long ago, or of an unknown platform, was prefetched")
	}
	hits := e.api.hits.Load()
	h.prefetchOnce(context.Background())
	if e.api.hits.Load() != hits {
		t.Errorf("a second pass fetched files already held: %d more requests", e.api.hits.Load()-hits)
	}
}

func TestHomebrewMetadata_RateLimitPerAddress(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 0.001, 2)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	for i, want := range []int{200, 200, 429} {
		if rec := e.get(tahoe); rec.Code != want {
			t.Errorf("request %d = %d, want %d", i, rec.Code, want)
		}
	}
	for addr, key := range map[string]string{
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1": "2001:db8:1:2::/64",
		"192.0.2.10":           "192.0.2.10",
	} {
		if got := clientAddressKey(addr); got != key {
			t.Errorf("clientAddressKey(%s) = %s, want %s", addr, got, key)
		}
	}
}

// The metadata route is the only homebrew route that answers without a token.
func TestHomebrewRoutes_OnlyMetadataIsUnauthenticated(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	engine, ok := NewRouter(e.deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter is not a *gin.Engine")
	}
	open := 0
	for _, r := range engine.Routes() {
		if !strings.HasPrefix(r.Path, "/homebrew/") {
			continue
		}
		if r.Path == "/homebrew/api/*file" {
			open++
			continue
		}
		path := strings.NewReplacer(":slug", "brew", "*path", "homebrew/core/jq/manifests/1.8.2").Replace(r.Path)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(r.Method, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token = %d, want 401", r.Method, r.Path, rec.Code)
		}
	}
	if open != 2 {
		t.Errorf("the metadata route is registered for %d methods, want GET and HEAD", open)
	}
}

// A copy held below the floor the seed job publishes later is never served
// again, even when an origin as far behind answers 304 to it.
func TestHomebrewMetadata_FloorRisesPastTheCopyHeld(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	at := int64(1793888870)
	e.api.put(tahoe, fakeSigned(packagesPayload(at, "old")), e.clock)
	if rec := e.get(tahoe); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	e.bottles.mu.Lock()
	e.bottles.generations[homebrewpackage.PackagesGeneration] = homebrewpackage.Generation{ContentDigest: "sha256:x", LastModified: time.Unix(at+3*3600, 0).UTC()}
	e.bottles.mu.Unlock()
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(tahoe); rec.Code == http.StatusOK {
		t.Fatalf("a copy below the floor was served after a 304: %q", rec.Body.String())
	}
	// It stays gone within the TTL too.
	if rec := e.get(tahoe); rec.Code == http.StatusOK {
		t.Fatal("a copy below the floor was served from memory")
	}
}

// A failed refresh is not repeated on every request.
func TestHomebrewMetadata_FailuresAreNotRetriedPerRequest(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "jq")), e.clock)
	e.get(tahoe)
	e.api.set(func(a *fakeBrewAPI) { a.fail = http.StatusInternalServerError })
	e.advance(2 * homebrewMetadataTTL)
	before := e.api.hits.Load()
	for range 20 {
		if rec := e.get(tahoe); rec.Code != http.StatusOK {
			t.Fatalf("= %d", rec.Code)
		}
	}
	if n := e.api.hits.Load() - before; n != 1 {
		t.Errorf("20 requests during a failure asked upstream %d times, want 1", n)
	}
	// With nothing held, the 502 is remembered too.
	linux := "internal/packages.x86_64_linux.jws.json"
	before = e.api.hits.Load()
	for range 10 {
		if rec := e.get(linux); rec.Code != http.StatusBadGateway {
			t.Fatalf("= %d", rec.Code)
		}
	}
	if n := e.api.hits.Load() - before; n != 1 {
		t.Errorf("10 failing requests with nothing held asked upstream %d times, want 1", n)
	}
}

// Steps back within the skew do not add up.
func TestHomebrewMetadata_LegacySkewDoesNotAccumulate(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	file := "cask.jws.json"
	start := e.clock.Add(-time.Hour)
	e.api.put(file, fakeSigned(`["0"]`), start)
	e.get(file)
	for i := 1; i <= 6; i++ {
		e.api.put(file, fakeSigned(fmt.Sprintf(`["%d"]`, i)), start.Add(-time.Duration(i)*9*time.Minute))
		e.advance(2 * homebrewMetadataTTL)
		e.get(file)
	}
	// Each answer was 9 minutes behind the one before: within the skew of the
	// copy held, so the order stays at the first, and the last two (45 and 54
	// minutes back) are refused.
	rec := e.get(file)
	if bytes.Contains(rec.Body.Bytes(), []byte(`6`)) || bytes.Contains(rec.Body.Bytes(), []byte(`5`)) {
		t.Fatalf("stepped back past the skew: %q", rec.Body.String())
	}
}

// One 404 does not take away a copy held.
func TestHomebrewMetadata_404KeepsTheCopyHeld(t *testing.T) {
	e := newMetadataEnv(t, 1<<20, 1000, 1000)
	body := fakeSigned(packagesPayload(1793888870, "jq"))
	e.api.put(tahoe, body, e.clock)
	e.get(tahoe)
	e.api.set(func(a *fakeBrewAPI) { a.fail = http.StatusNotFound })
	e.advance(2 * homebrewMetadataTTL)
	if rec := e.get(tahoe); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("after a 404 = %d", rec.Code)
	}
}

// The route keeps its copies in a directory of its own and removes nothing
// else.
func TestHomebrewMetadata_OwnDirectoryOnly(t *testing.T) {
	dir := t.TempDir()
	keep := dir + "/operator-file"
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := dir + "/" + homebrewMetadataDirPrefix + "old"
	if err := os.Mkdir(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(stale, old, old)
	live := dir + "/" + homebrewMetadataDirPrefix + "other-process"
	_ = os.Mkdir(live, 0o700)
	h, err := newHomebrewMetadata(Deps{}, HomebrewMetadataOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("an operator's file was removed")
	}
	if _, err := os.Stat(live); err != nil {
		t.Error("another process's directory was removed")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("a stale directory of an earlier process was kept")
	}
	if !strings.HasPrefix(h.dir, dir+"/"+homebrewMetadataDirPrefix) {
		t.Errorf("own directory %s", h.dir)
	}
}

func TestHomebrewMetadata_Budget(t *testing.T) {
	e := newMetadataEnv(t, 1, 1000, 1000)
	linux := "internal/packages.x86_64_linux.jws.json"
	e.api.put(tahoe, fakeSigned(packagesPayload(1793888870, "tahoe")), e.clock)
	e.api.put(linux, fakeSigned(packagesPayload(1793888870, "linux")), e.clock)
	e.get(tahoe)
	e.get(linux)
	// Over budget, the least recently used copy went; the file is fetched
	// again when asked for.
	before := e.api.hits.Load()
	if rec := e.get(tahoe); rec.Code != http.StatusOK || e.api.hits.Load() != before+1 {
		t.Fatalf("evicted file = %d after %d requests", rec.Code, e.api.hits.Load()-before)
	}
}
