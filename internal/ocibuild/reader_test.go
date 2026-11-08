package ocibuild

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	nginxPlatform    = "sha256:5cb45c65713151f856f6b64f6a9b6a96b74d6a10709a7aa18919a444fd00bffa"
	nginxAttestation = "sha256:3da6f2d7175b7c4bbb26e1e1922b47651b499e8a6f6493699a88dded7a16e5f1"
	nginxStatement   = "sha256:4582dace95e207d4a18b3ae0a98a449d5d103e5480cf3071d22cb021602b31f4"
)

var nginxKey = Key{TenantID: "t1", RegistryID: "r1", Name: "library/nginx", Digest: nginxPlatform}

// memStore is a Store holding one row and a fixed link.
type memStore struct {
	Store
	rec   Record
	found bool
	link  Link
	saved []Record
}

func (s *memStore) Get(context.Context, Key) (Record, bool, error) { return s.rec, s.found, nil }
func (s *memStore) AttestationFor(context.Context, Key) (Link, error) {
	return s.link, nil
}

func (s *memStore) Save(_ context.Context, rec Record) error {
	s.saved = append(s.saved, rec)
	return nil
}

// fakeSource serves content by path; cached paths are read with fetch unset.
type fakeSource struct {
	mirror    ocimirror.Mirror
	mirrorErr error
	cached    map[string][]byte
	upstream  map[string][]byte
	err       error
	fetches   []string
}

func (f *fakeSource) Mirror(context.Context, Key) (ocimirror.Mirror, error) {
	return f.mirror, f.mirrorErr
}

func (f *fakeSource) Read(_ context.Context, _ Key, _ ocimirror.Mirror, path string, limit int64, fetch bool) ([]byte, error) {
	if b, ok := f.cached[path]; ok {
		return b, nil
	}
	if !fetch {
		return nil, ErrNotCached
	}
	f.fetches = append(f.fetches, path)
	if f.err != nil {
		return nil, f.err
	}
	b, ok := f.upstream[path]
	if !ok {
		return nil, ErrNotFound
	}
	return b, nil
}

func nginxContent(t *testing.T) map[string][]byte {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return map[string][]byte{
		"manifests/" + nginxAttestation: read("nginx-attestation-manifest.json"),
		"blobs/" + nginxStatement:       read("nginx-v02.json"),
	}
}

func fetchMirror() ocimirror.Mirror {
	return ocimirror.Mirror{Host: "ghcr.io", RegistryID: "r1", TenantID: "t1", BuildInfo: registries.BuildInfoAuto}
}

func anonymousHub() ocimirror.Mirror {
	return ocimirror.Mirror{Host: "registry-1.docker.io", RegistryID: "r1", TenantID: "t1", BuildInfo: registries.BuildInfoAuto}
}

func TestModeOf(t *testing.T) {
	credentialedHub := anonymousHub()
	credentialedHub.CredentialID = "c1"
	forcedFetch := anonymousHub()
	forcedFetch.BuildInfo = registries.BuildInfoFetch
	off := fetchMirror()
	off.BuildInfo = registries.BuildInfoOff
	cases := []struct {
		name string
		m    ocimirror.Mirror
		want Mode
	}{
		{"auto, anonymous Hub", anonymousHub(), ModeCache},
		{"auto, credentialed Hub", credentialedHub, ModeFetch},
		{"auto, other upstream", fetchMirror(), ModeFetch},
		{"unset means auto", ocimirror.Mirror{Host: "docker.io"}, ModeCache},
		{"fetch on anonymous Hub", forcedFetch, ModeFetch},
		{"off", off, ModeOff},
	}
	for _, tc := range cases {
		if got := ModeOf(tc.m); got != tc.want {
			t.Errorf("%s: ModeOf = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestRead_FetchesAndParses(t *testing.T) {
	src := &fakeSource{mirror: fetchMirror(), upstream: nginxContent(t)}
	r := &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	out, err := r.Read(context.Background(), Record{Key: nginxKey})
	if err != nil || out.State != StateFetched || out.Att == nil {
		t.Fatalf("Read = %+v, %v", out, err)
	}
	if out.Att.ManifestDigest != nginxAttestation || out.Att.StatementDigest != nginxStatement || !out.Att.SubjectMatches || out.Att.SourcePath != "mainline/debian/Dockerfile" {
		t.Fatalf("attestation = %+v", out.Att)
	}
	if len(src.fetches) != 2 {
		t.Fatalf("upstream reads = %v, want the manifest and the statement only", src.fetches)
	}
}

func TestRead_CacheModeReadsWhatClientsPulled(t *testing.T) {
	src := &fakeSource{mirror: anonymousHub(), cached: nginxContent(t)}
	r := &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	out, err := r.Read(context.Background(), Record{Key: nginxKey})
	if err != nil || out.State != StateFetched {
		t.Fatalf("Read = %+v, %v", out, err)
	}
	if len(src.fetches) != 0 {
		t.Fatalf("a cache-only mirror read the upstream: %v", src.fetches)
	}

	// Nothing cached: not_cached, and worth waiting for.
	src = &fakeSource{mirror: anonymousHub(), upstream: nginxContent(t)}
	r.Source = src
	out, err = r.Read(context.Background(), Record{Key: nginxKey})
	if err != nil || out.State != StateNotCached || !out.Wait || len(src.fetches) != 0 {
		t.Fatalf("Read = %+v, %v, fetches %v; want not_cached with no upstream read", out, err, src.fetches)
	}
}

func TestRead_Outcomes(t *testing.T) {
	content := nginxContent(t)
	off := fetchMirror()
	off.BuildInfo = registries.BuildInfoOff
	linked := Link{ParentSeen: true, AttestationDigest: nginxAttestation}
	tampered := map[string][]byte{"manifests/" + nginxAttestation: content["manifests/"+nginxAttestation], "blobs/" + nginxStatement: []byte(`{"tampered":true}`)}
	sbomOnly := []byte(`{"layers":[{"mediaType":"application/vnd.in-toto+json","digest":"` + nginxStatement + `","size":10,"annotations":{"in-toto.io/predicate-type":"https://spdx.dev/Document"}}]}`)
	huge := []byte(`{"layers":[{"mediaType":"application/vnd.in-toto+json","digest":"` + nginxStatement + `","size":99999999,"annotations":{"in-toto.io/predicate-type":"https://slsa.dev/provenance/v1"}}]}`)

	cases := []struct {
		name     string
		src      *fakeSource
		link     Link
		want     State
		wait     bool
		contains string
	}{
		{"registry gone", &fakeSource{mirrorErr: ErrNoMirror}, linked, StateSkipped, false, "no longer"},
		{"setting off", &fakeSource{mirror: off}, linked, StateSkipped, false, "off"},
		{"no index yet", &fakeSource{mirror: fetchMirror()}, Link{}, StateNone, true, "no recorded index"},
		{"index from before the link", &fakeSource{mirror: fetchMirror()}, Link{ParentSeen: true, Unlinked: true}, StateUnlinked, false, ""},
		{"index lists no attestation", &fakeSource{mirror: fetchMirror()}, Link{ParentSeen: true}, StateNone, false, "no attestation"},
		{"upstream lost it", &fakeSource{mirror: fetchMirror(), upstream: map[string][]byte{}}, linked, StateError, false, "does not have"},
		{"statement not matching its digest", &fakeSource{mirror: fetchMirror(), upstream: tampered}, linked, StateMalformed, false, "digest"},
		{"SBOM only", &fakeSource{mirror: fetchMirror(), upstream: map[string][]byte{"manifests/" + nginxAttestation: sbomOnly}}, linked, StateNone, false, "no SLSA"},
		{"provenance over the cap", &fakeSource{mirror: fetchMirror(), upstream: map[string][]byte{"manifests/" + nginxAttestation: huge}}, linked, StateTooLarge, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The manifests above are not the real ones, so skip the digest
			// check on them by caching them under their own digest.
			for path, b := range tc.src.upstream {
				if strings.HasPrefix(path, "manifests/") && string(b) != string(content[path]) {
					delete(tc.src.upstream, path)
					tc.link.AttestationDigest = digestOf(b)
					tc.src.upstream["manifests/"+tc.link.AttestationDigest] = b
				}
			}
			r := &Reader{Store: &memStore{link: tc.link}, Source: tc.src}
			out, err := r.Read(context.Background(), Record{Key: nginxKey})
			if err != nil || out.State != tc.want || out.Wait != tc.wait || !strings.Contains(out.Reason, tc.contains) {
				t.Fatalf("Read = %+v, %v; want %s (wait %v) with %q", out, err, tc.want, tc.wait, tc.contains)
			}
		})
	}
}

// A row read before (a new parser asks again) is parsed from the statement it
// found, still in the cache: no attestation manifest, no upstream request.
func TestRead_ReparsesTheCachedStatement(t *testing.T) {
	content := nginxContent(t)
	statement := map[string][]byte{"blobs/" + nginxStatement: content["blobs/"+nginxStatement]}
	prev := Record{Key: nginxKey, State: StatePending, AttestationDigest: nginxAttestation, StatementDigest: nginxStatement}
	linked := Link{ParentSeen: true, AttestationDigest: nginxAttestation}

	// Neither the cache nor the upstream has the attestation manifest.
	src := &fakeSource{mirror: fetchMirror(), cached: statement, upstream: map[string][]byte{}}
	r := &Reader{Store: &memStore{link: linked}, Source: src}
	out, err := r.Read(context.Background(), prev)
	if err != nil || out.State != StateFetched || out.Att == nil || out.Att.ManifestDigest != nginxAttestation || out.Att.StatementDigest != nginxStatement {
		t.Fatalf("Read = %+v, %v; want fetched from the cached statement", out, err)
	}
	if len(src.fetches) != 0 {
		t.Fatalf("upstream reads = %v, want none", src.fetches)
	}

	// The same under a cache-only mirror.
	src = &fakeSource{mirror: anonymousHub(), cached: statement}
	r.Source = src
	if out, err := r.Read(context.Background(), prev); err != nil || out.State != StateFetched {
		t.Fatalf("cache-only Read = %+v, %v; want fetched", out, err)
	}

	// The index links another attestation now: read it afresh.
	src = &fakeSource{mirror: fetchMirror(), cached: statement, upstream: content}
	r = &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	stale := prev
	stale.AttestationDigest = "sha256:" + strings.Repeat("9", 64)
	if out, err := r.Read(context.Background(), stale); err != nil || out.State != StateFetched || len(src.fetches) != 1 {
		t.Fatalf("Read = %+v, %v, fetches %v; want the manifest fetched again", out, err, src.fetches)
	}

	// The statement left the cache: read it afresh too.
	src = &fakeSource{mirror: fetchMirror(), upstream: content}
	r.Source = src
	if out, err := r.Read(context.Background(), prev); err != nil || out.State != StateFetched || len(src.fetches) != 2 {
		t.Fatalf("Read = %+v, %v, fetches %v; want manifest and statement fetched", out, err, src.fetches)
	}
}

// A read that stops after the attestation manifest keeps the digests it found,
// so the next one can go straight to the statement.
func TestRead_KeepsWhatItFound(t *testing.T) {
	content := nginxContent(t)
	manifest := map[string][]byte{"manifests/" + nginxAttestation: content["manifests/"+nginxAttestation]}
	src := &fakeSource{mirror: anonymousHub(), cached: manifest}
	r := &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	out, err := r.Read(context.Background(), Record{Key: nginxKey})
	if err != nil || out.State != StateNotCached || out.AttestationDigest != nginxAttestation || out.StatementDigest != nginxStatement {
		t.Fatalf("Read = %+v, %v; want not_cached with both digests", out, err)
	}
}

func TestRead_RetriesTransientFailures(t *testing.T) {
	throttled := &ThrottledError{Reason: "backoff", RetryAfter: time.Minute}
	src := &fakeSource{mirror: fetchMirror(), err: throttled}
	r := &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	if _, err := r.Read(context.Background(), Record{Key: nginxKey}); !errors.Is(err, throttled) {
		t.Fatalf("Read err = %v, want the throttling", err)
	}
}

func TestWorker(t *testing.T) {
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	job := func(age time.Duration, attempt int) *river.Job[FetchArgs] {
		j := &river.Job[FetchArgs]{Args: FetchArgs{TenantID: "t1", RegistryID: "r1", Name: "library/nginx", Digest: nginxPlatform}}
		j.JobRow = new(rivertype.JobRow)
		j.CreatedAt, j.Attempt, j.MaxAttempts = now.Add(-age), attempt, 5
		return j
	}
	pending := Record{Key: nginxKey, State: StatePending}
	linked := Link{ParentSeen: true, AttestationDigest: nginxAttestation}
	var snooze *river.JobSnoozeError

	t.Run("fetched", func(t *testing.T) {
		store := &memStore{rec: pending, found: true, link: linked}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: &fakeSource{mirror: fetchMirror(), upstream: nginxContent(t)}}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Second, 1)); err != nil {
			t.Fatal(err)
		}
		if len(store.saved) != 1 || store.saved[0].State != StateFetched || store.saved[0].ParserVersion != ParserVersion || !store.saved[0].CheckedAt.Equal(now) {
			t.Fatalf("saved %+v", store.saved)
		}
	})
	t.Run("not pending", func(t *testing.T) {
		store := &memStore{rec: Record{Key: nginxKey, State: StateFetched}, found: true}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: &fakeSource{}}}
		if err := w.Work(context.Background(), job(time.Second, 1)); err != nil || len(store.saved) != 0 {
			t.Fatalf("err %v, saved %+v", err, store.saved)
		}
	})
	t.Run("waits, then keeps the outcome", func(t *testing.T) {
		store := &memStore{rec: pending, found: true, link: linked}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: &fakeSource{mirror: anonymousHub()}}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Second, 1)); !errors.As(err, &snooze) || len(store.saved) != 0 {
			t.Fatalf("young job: err %v, saved %+v; want a snooze", err, store.saved)
		}
		if err := w.Work(context.Background(), job(waitWindow+time.Second, 1)); err != nil || len(store.saved) != 1 || store.saved[0].State != StateNotCached {
			t.Fatalf("old job: err %v, saved %+v; want not_cached", err, store.saved)
		}
	})
	t.Run("throttled", func(t *testing.T) {
		store := &memStore{rec: pending, found: true, link: linked}
		src := &fakeSource{mirror: fetchMirror(), err: &ThrottledError{Reason: "quota", RetryAfter: time.Hour}}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: src}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Minute, 1)); !errors.As(err, &snooze) {
			t.Fatalf("err %v, want a snooze", err)
		}
		if err := w.Work(context.Background(), job(throttleWindow+time.Minute, 1)); err != nil || len(store.saved) != 1 || store.saved[0].State != StateError {
			t.Fatalf("throttled past the window: err %v, saved %+v; want an error row", err, store.saved)
		}
	})
	t.Run("failure retried, then recorded", func(t *testing.T) {
		store := &memStore{rec: pending, found: true, link: linked}
		src := &fakeSource{mirror: fetchMirror(), err: errors.New("connection reset")}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: src}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Minute, 1)); err == nil || len(store.saved) != 0 {
			t.Fatalf("first attempt: err %v, saved %+v; want a retry", err, store.saved)
		}
		if err := w.Work(context.Background(), job(time.Minute, 5)); err != nil || len(store.saved) != 1 || store.saved[0].State != StateError || store.saved[0].Attempts != 5 {
			t.Fatalf("last attempt: err %v, saved %+v; want an error row", err, store.saved)
		}
	})
	t.Run("a failure keeps what the last read found", func(t *testing.T) {
		read := pending
		read.AttestationDigest, read.StatementDigest = nginxAttestation, nginxStatement
		store := &memStore{rec: read, found: true, link: linked}
		src := &fakeSource{mirror: fetchMirror(), err: errors.New("connection reset")}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: src}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Minute, 5)); err != nil || len(store.saved) != 1 {
			t.Fatalf("err %v, saved %+v", err, store.saved)
		}
		if s := store.saved[0]; s.AttestationDigest != nginxAttestation || s.StatementDigest != nginxStatement {
			t.Fatalf("saved %+v; want the digests kept", s)
		}
	})
	t.Run("a re-read from the cache saves its digests", func(t *testing.T) {
		read := pending
		read.AttestationDigest, read.StatementDigest = nginxAttestation, nginxStatement
		store := &memStore{rec: read, found: true, link: linked}
		cached := map[string][]byte{"blobs/" + nginxStatement: nginxContent(t)["blobs/"+nginxStatement]}
		w := &Worker{Store: store, Reader: &Reader{Store: store, Source: &fakeSource{mirror: fetchMirror(), cached: cached}}, Now: func() time.Time { return now }}
		if err := w.Work(context.Background(), job(time.Second, 1)); err != nil || len(store.saved) != 1 {
			t.Fatalf("err %v, saved %+v", err, store.saved)
		}
		if s := store.saved[0]; s.State != StateFetched || s.ParserVersion != ParserVersion || s.StatementDigest != nginxStatement {
			t.Fatalf("saved %+v", s)
		}
	})
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
