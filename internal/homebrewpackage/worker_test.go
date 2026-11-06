package homebrewpackage

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/registry"
)

type fakeStore struct {
	mu    sync.Mutex
	inUse bool
	// gen is the job's own file's generation (formula.jws.json, or
	// advisories.json for the advisory job); others holds the rest.
	gen       *Generation
	others    map[string]Generation
	rows      []BottleRow
	formulae  []Formula
	conflicts []Conflict
	swept     time.Time
}

func (s *fakeStore) PutBottles(_ context.Context, rows []BottleRow) (PutResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, rows...)
	return PutResult{Inserted: len(rows), Conflicts: s.conflicts}, nil
}

func (s *fakeStore) PutFormulae(_ context.Context, f []Formula) error {
	s.formulae = f
	return nil
}

func jobFile(file string) bool { return file == FormulaFile || file == AdvisoriesFile }

func (s *fakeStore) Generation(_ context.Context, file string) (Generation, bool, error) {
	if !jobFile(file) {
		g, ok := s.others[file]
		return g, ok, nil
	}
	if s.gen == nil {
		return Generation{}, false, nil
	}
	return *s.gen, true, nil
}

func (s *fakeStore) PublishGeneration(_ context.Context, file string, g Generation) error {
	if !jobFile(file) {
		if s.others == nil {
			s.others = map[string]Generation{}
		}
		s.others[file] = g
		return nil
	}
	s.gen = &g
	return nil
}

// hourPasses makes the generation held old enough for the next run to fetch.
func (s *fakeStore) hourPasses() {
	if s.gen != nil {
		s.gen.VerifiedAt = s.gen.VerifiedAt.Add(-SeedInterval)
	}
}

func (s *fakeStore) SweepIndexBodies(_ context.Context, cutoff time.Time) (int64, error) {
	s.swept = cutoff
	return 0, nil
}

func (s *fakeStore) ConflictCount(context.Context) (int64, error) { return 0, nil }

func (s *fakeStore) InUse(context.Context) (bool, error) { return s.inUse, nil }

func (s *fakeStore) Bottle(context.Context, string) (BottleRow, bool, error) {
	return BottleRow{}, false, nil
}

func (s *fakeStore) BottleTags(context.Context) ([]string, error) { return nil, nil }

func (s *fakeStore) License(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}

func (s *fakeStore) Formula(context.Context, string) (string, string, bool, error) {
	return "", "", false, nil
}

func (s *fakeStore) StoredIndex(context.Context, string, string, string) (StoredIndex, bool, error) {
	return StoredIndex{}, false, nil
}

func (s *fakeStore) PutIndex(context.Context, string, string, string, string, StoredIndex) error {
	return nil
}

func (s *fakeStore) VerifyIndex(context.Context, string, string, string, string, time.Time) error {
	return nil
}

// withTestKey makes VerifyJWS trust a key the test signs with.
func withTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	prev := homebrewKey
	homebrewKey = &k.PublicKey
	t.Cleanup(func() { homebrewKey = prev })
	return k
}

func sign(t *testing.T, k *rsa.PrivateKey, payload string) []byte {
	t.Helper()
	protected := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"PS512","b64":false,"crit":["b64"]}`))
	h := sha512.Sum512([]byte(protected + "." + payload))
	sig, err := rsa.SignPSS(rand.Reader, k, crypto.SHA512, h[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{
		"payload":    payload,
		"signatures": []map[string]any{{"protected": protected, "header": map[string]string{"kid": "homebrew-1"}, "signature": base64.URLEncoding.EncodeToString(sig)}},
	})
	return b
}

const jqDigest = "d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab"

const formulaList = `[{"name":"jq","tap":"homebrew/core","revision":0,"version_scheme":0,"license":"MIT","versions":{"stable":"1.8.2"},
 "bottle":{"stable":{"rebuild":1,"root_url":"https://ghcr.io/v2/homebrew/core","files":{
  "arm64_sonoma":{"url":"https://ghcr.io/v2/homebrew/core/jq/blobs/sha256:` + jqDigest + `","sha256":"` + jqDigest + `"}}}}}]`

type upstream struct {
	srv      *httptest.Server
	requests []*http.Request
	respond  func(w http.ResponseWriter, r *http.Request)
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.requests = append(u.requests, r)
		u.respond(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func worker(store *fakeStore, u *upstream, now time.Time) *SeedWorker {
	return &SeedWorker{
		Store:  store,
		Client: &MetadataClient{HTTP: u.srv.Client(), BaseURL: u.srv.URL + "/api/"},
		Now:    func() time.Time { return now },
	}
}

var now = time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

type fakeIndexes struct {
	tags    map[string][]string
	bodies  map[string][]byte // repository:tag → body
	fail    map[string]bool
	fetched []string
}

func (f *fakeIndexes) Tags(_ context.Context, repo string) ([]string, error) {
	return f.tags[repo], nil
}

func (f *fakeIndexes) Index(_ context.Context, repo, tag string) ([]byte, error) {
	key := repo + ":" + tag
	f.fetched = append(f.fetched, key)
	if f.fail[key] {
		return nil, errors.New("ghcr.io unreachable")
	}
	return f.bodies[key], nil
}

// brew fetches portable Ruby by digest without its index, so the seed job
// reads every portable Ruby index itself, each once per process.
func TestSeed_IndexesPortableRuby(t *testing.T) {
	legacy, err := os.ReadFile("testdata/portable-ruby-legacy-3.3.5.json")
	if err != nil {
		t.Fatal(err)
	}
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	store := &fakeStore{inUse: true}
	idx := &fakeIndexes{
		tags:   map[string][]string{LegacyPortableRubyRepository: {"3.3.5", "3.3.4"}, CorePrefix + PortableRuby: {}},
		bodies: map[string][]byte{LegacyPortableRubyRepository + ":3.3.5": legacy},
		fail:   map[string]bool{LegacyPortableRubyRepository + ":3.3.4": true},
	}
	w := worker(store, u, now)
	w.Indexes = idx
	// The formula metadata is down; portable Ruby is indexed anyway.
	if err := w.Work(context.Background(), &river.Job[SeedArgs]{}); err == nil {
		t.Fatal("the seed did not fail")
	}
	if len(store.rows) != 3 {
		t.Fatalf("rows = %+v, want the three bottles of 3.3.5", store.rows)
	}
	for _, r := range store.rows {
		if r.Formula != PortableRuby || r.Repository != LegacyPortableRubyRepository || r.Version != "3.3.5" {
			t.Errorf("row = %+v", r)
		}
	}
	// A second run fetches only the tag that failed.
	idx.fetched = nil
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	if len(idx.fetched) != 1 || idx.fetched[0] != LegacyPortableRubyRepository+":3.3.4" {
		t.Errorf("second run fetched %v", idx.fetched)
	}
	// Nothing is fetched while no homebrew registry exists.
	idle := &fakeStore{}
	idx.fetched = nil
	w = worker(idle, u, now)
	w.Indexes = idx
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	if len(idx.fetched) != 0 {
		t.Errorf("an idle run fetched %v", idx.fetched)
	}
}

// The job publishes the generation time one packages file states, and only
// ever moves it forward, whatever formulae.brew.sh answers.
func TestSeed_PublishesThePackagesFloor(t *testing.T) {
	k := withTestKey(t)
	u := newUpstream(t)
	at := int64(1793888925)
	var packages []byte
	u.respond = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/internal/packages.x86_64_linux.jws.json" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(packages)
	}
	store := &fakeStore{inUse: true}
	w := worker(store, u, now)
	floor := func() time.Time {
		g, ok, _ := store.Generation(context.Background(), PackagesGeneration)
		if !ok {
			return time.Time{}
		}
		return g.LastModified
	}
	for _, tc := range []struct {
		generatedAt int64
		want        int64
	}{{at, at}, {at - 3600, at}, {at + 600, at + 600}} {
		packages = sign(t, k, fmt.Sprintf(`{"metadata":{"bottle_tag":"x86_64_linux","generated_at":%d},"formulae":{}}`, tc.generatedAt))
		_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
		if got := floor(); !got.Equal(time.Unix(tc.want, 0).UTC()) {
			t.Errorf("after a file of %d the floor is %v, want %d", tc.generatedAt, got, tc.want)
		}
	}
	// One signed by another key moves nothing.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	packages = sign(t, other, fmt.Sprintf(`{"metadata":{"generated_at":%d}}`, at+7200))
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	if got := floor(); !got.Equal(time.Unix(at+600, 0).UTC()) {
		t.Errorf("an unsigned file moved the floor to %v", got)
	}
}

// The job looks every CheckInterval, and fetches only when the verified file
// is an hour old, so the first homebrew registry is seeded within minutes.
func TestSeed_FetchesOnlyWhenDue(t *testing.T) {
	k := withTestKey(t)
	u := newUpstream(t)
	body := sign(t, k, formulaList)
	u.respond = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/formula.jws.json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}
	store := &fakeStore{inUse: true}
	w := worker(store, u, now)
	fetches := func() (n int) {
		for _, r := range u.requests {
			if r.URL.Path == "/api/formula.jws.json" {
				n++
			}
		}
		return n
	}
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	before := len(u.requests)
	w.Now = func() time.Time { return now.Add(SeedInterval - CheckInterval) }
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	if fetches() != 1 || len(u.requests) != before {
		t.Fatalf("a run within the hour asked upstream: %d formula fetches, %d requests after %d", fetches(), len(u.requests), before)
	}
	w.Now = func() time.Time { return now.Add(SeedInterval) }
	_ = w.Work(context.Background(), &river.Job[SeedArgs]{})
	if fetches() != 2 {
		t.Fatalf("a run an hour later fetched %d times in all, want 2", fetches())
	}
}

func TestSeed_IdleWithoutRegistries(t *testing.T) {
	u := newUpstream(t)
	store := &fakeStore{}
	if err := worker(store, u, now).Work(context.Background(), &river.Job[SeedArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(u.requests) != 0 || store.gen != nil {
		t.Errorf("idle run fetched %d times, generation %+v", len(u.requests), store.gen)
	}
}

func TestSeed_AppliesThenRevalidates(t *testing.T) {
	k := withTestKey(t)
	u := newUpstream(t)
	body := sign(t, k, formulaList)
	u.respond = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/packages.x86_64_linux.jws.json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path != "/api/formula.jws.json" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("If-None-Match") == `W/"g1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `W/"g1"`)
		w.Header().Set("Last-Modified", "Thu, 05 Nov 2026 23:41:39 GMT")
		_, _ = w.Write(body)
	}
	store := &fakeStore{inUse: true}
	w := worker(store, u, now)
	if err := w.Work(context.Background(), &river.Job[SeedArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 1 || store.rows[0].Digest != "sha256:"+jqDigest || store.rows[0].Formula != "jq" ||
		store.rows[0].VersionScheme == nil || store.rows[0].Source != SourceSignedMetadata {
		t.Fatalf("rows = %+v", store.rows)
	}
	if len(store.formulae) != 1 || store.formulae[0].Tag() != "1.8.2-1" {
		t.Errorf("formulae = %+v", store.formulae)
	}
	lm := time.Date(2026, 11, 5, 23, 41, 39, 0, time.UTC)
	if store.gen == nil || store.gen.ETag != `W/"g1"` || !store.gen.LastModified.Equal(lm) || !store.gen.VerifiedAt.Equal(now) {
		t.Errorf("generation = %+v", store.gen)
	}
	if !store.swept.Equal(now.Add(-bodyRetention)) {
		t.Errorf("swept before %v", store.swept)
	}

	// Unchanged upstream: a 304, which only moves verified_at.
	later := now.Add(time.Hour)
	w.Now = func() time.Time { return later }
	if err := w.Work(context.Background(), &river.Job[SeedArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 1 {
		t.Errorf("a 304 wrote rows: %d", len(store.rows))
	}
	if store.gen.ETag != `W/"g1"` || !store.gen.LastModified.Equal(lm) || !store.gen.VerifiedAt.Equal(later) {
		t.Errorf("generation after 304 = %+v", store.gen)
	}
	digest := store.gen.ContentDigest
	if len(digest) != len("sha256:")+64 {
		t.Fatalf("content digest %q", digest)
	}

	// Another origin: the same file with its own ETag and a Last-Modified a
	// second earlier, as formulae.brew.sh serves. Nothing is applied, the
	// origin's ETag is kept for its next 304, and Last-Modified stays put.
	u.respond = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `W/"g0"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `W/"g0"`)
		w.Header().Set("Last-Modified", "Thu, 05 Nov 2026 23:41:38 GMT")
		_, _ = w.Write(body)
	}
	store.hourPasses()
	if err := w.Work(context.Background(), &river.Job[SeedArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 1 || len(store.formulae) != 1 {
		t.Errorf("an unchanged payload was applied again: %d rows", len(store.rows))
	}
	if store.gen.ContentDigest != digest || store.gen.ETag != `W/"g0"` || !store.gen.LastModified.Equal(lm) {
		t.Errorf("generation after the other origin = %+v", store.gen)
	}

	// New content is applied.
	changed := sign(t, k, strings.Replace(formulaList, `"1.8.2"`, `"1.8.3"`, 1))
	u.respond = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `W/"g2"`)
		_, _ = w.Write(changed)
	}
	store.hourPasses()
	if err := w.Work(context.Background(), &river.Job[SeedArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(store.rows) != 2 || store.rows[1].Version != "1.8.3" || store.gen.ContentDigest == digest || store.gen.ETag != `W/"g2"` {
		t.Errorf("new content: rows %+v, generation %+v", store.rows, store.gen)
	}
}

func TestSeed_NotModifiedWithoutAGenerationFails(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) }
	store := &fakeStore{inUse: true}
	if err := worker(store, u, now).Work(context.Background(), &river.Job[SeedArgs]{}); err == nil || store.gen != nil {
		t.Fatalf("err = %v, generation %+v", err, store.gen)
	}
}

func TestSeed_RejectsWhatMustNotApply(t *testing.T) {
	k := withTestKey(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"signed by another key": sign(t, other, formulaList),
		"not a formula list":    sign(t, k, `{"jq":"homebrew/cask"}`),
		"no bottles":            sign(t, k, `[]`),
		"unsigned":              []byte(`{"payload":"[]","signatures":[]}`),
	} {
		u := newUpstream(t)
		u.respond = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
		store := &fakeStore{inUse: true}
		err := worker(store, u, now).Work(context.Background(), &river.Job[SeedArgs]{})
		var cancel *river.JobCancelError
		if !errors.As(err, &cancel) {
			t.Errorf("%s: err = %v, want the job cancelled", name, err)
		}
		if len(store.rows) != 0 || store.gen != nil {
			t.Errorf("%s: applied %d rows, generation %+v", name, len(store.rows), store.gen)
		}
	}
}

// A throttled upstream fails the attempt as an upstream status, so River
// retries and the gateway's backoff window sees the 429.
func TestSeed_ThrottledIsRetried(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	store := &fakeStore{inUse: true}
	err := worker(store, u, now).Work(context.Background(), &river.Job[SeedArgs]{})
	var st *registry.ErrUpstreamStatus
	var cancel *river.JobCancelError
	if !errors.As(err, &st) || st.StatusCode != http.StatusTooManyRequests || st.RetryAfter != 30*time.Second || errors.As(err, &cancel) {
		t.Fatalf("err = %v, want a retryable 429 status", err)
	}
}

func TestMetadataClient_CallWrapsTheRequest(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }
	var wrapped int
	c := &MetadataClient{HTTP: u.srv.Client(), BaseURL: u.srv.URL + "/", Call: func(ctx context.Context, do func(context.Context) error) error {
		wrapped++
		if len(u.requests) != 0 {
			t.Error("request made before the wrapper ran")
		}
		return do(ctx)
	}}
	if _, err := c.Fetch(context.Background(), FormulaFile, ""); err != nil || wrapped != 1 || len(u.requests) != 1 {
		t.Fatalf("Fetch: %v, wrapped %d, requests %d", err, wrapped, len(u.requests))
	}
	refused := errors.New("backoff window open")
	c.Call = func(context.Context, func(context.Context) error) error { return refused }
	if _, err := c.Fetch(context.Background(), FormulaFile, ""); !errors.Is(err, refused) || len(u.requests) != 1 {
		t.Fatalf("a refused call reached upstream: %v, requests %d", err, len(u.requests))
	}
}

func TestMetadataClient_SizeCap(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20)
		for range maxMetadataBytes/len(chunk) + 1 {
			_, _ = w.Write(chunk)
		}
	}
	c := &MetadataClient{HTTP: u.srv.Client(), BaseURL: u.srv.URL + "/"}
	if _, err := c.Fetch(context.Background(), FormulaFile, ""); !errors.Is(err, ErrMetadataTooLarge) {
		t.Fatalf("err = %v, want ErrMetadataTooLarge", err)
	}
}
