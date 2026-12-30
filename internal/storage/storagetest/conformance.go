package storagetest

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// Backend describes a storage backend for RunConformance: how to build a
// store, and which behaviours the backend is expected to have. The suite
// reaches the store only through storage.Store, storage.Presigner,
// storage.Stater, storage.PrefixStore, storage.BucketChecker and
// storage.Committer, and skips the checks of an interface the store does not
// implement.
type Backend struct {
	// Name labels the run in test output.
	Name string

	// NewStore returns a store on an empty, writable area. The suite keeps
	// every key under a prefix of its own and removes what it wrote.
	NewStore func(t *testing.T) storage.Store

	// HTTPClient fetches presigned URLs; nil means a plain client with no
	// redirects and a short timeout.
	HTTPClient *http.Client

	// Caps are the behaviours of the presigned URLs the backend mints.
	Caps Capabilities

	// Public are stores built with a public endpoint that differs from the
	// endpoint the store connects to.
	Public []PublicVariant
}

// Capabilities describe what a backend's presigned URLs do. A flag set to
// false is a documented difference, not a failure: the suite still probes
// the behaviour, logs what it saw, and says so when the backend turns out
// to behave better than documented.
type Capabilities struct {
	// ServesURLs is true when the presigned URLs can actually be fetched. A
	// fake that mints URLs for a host that does not exist sets it false and
	// gets only the metadata checks.
	ServesURLs bool

	// ContentTypeFromKey: an object answers with the media type of its key's
	// extension (storage.ContentTypeFor) when no override is signed in.
	ContentTypeFromKey bool
	// ResponseOverrides: response-content-type and
	// response-content-disposition signed into the URL replace the stored
	// headers.
	ResponseOverrides bool
	// Range: a Range header on a presigned GET is honoured with a 206.
	Range bool
	// HeadRejected: a HEAD sent to a GET-signed URL is refused with a 403.
	HeadRejected bool
	// Expiry: a URL stops working once its TTL has passed.
	Expiry bool
	// ExpiredStatus is the status an expired URL answers; 0 means 403. GCS
	// answers 400 ExpiredToken.
	ExpiredStatus int
	// HostBinding: a URL signed for one host fails when requested with
	// another Host header.
	HostBinding bool
	// HostMismatchIsSignatureError: that failure is a 403 whose S3 error
	// code is SignatureDoesNotMatch. False where the Host header also picks
	// the bucket (virtual-hosted addressing), so the error is a different
	// one.
	HostMismatchIsSignatureError bool
}

// PublicVariant is a store whose endpoint is the backend itself and whose
// public endpoint is a different address, such as an ingress in front of
// the backend.
type PublicVariant struct {
	Name string
	// NewStore builds a store whose presigned URLs carry the public
	// endpoint's host, and the client that fetches them (one that trusts the
	// endpoint's certificate, for instance; nil means the Backend's). The
	// public endpoint must forward requests to the backend.
	NewStore func(t *testing.T) (storage.Store, *http.Client)
	// PreservesHost is true when the public endpoint forwards the Host
	// header it received (and the path). A URL then works through it. When
	// false it rewrites Host to the backend's, so the signature no longer
	// matches and the URL must be refused.
	PreservesHost bool
}

// RunConformance runs the storage conformance suite against b.
func RunConformance(t *testing.T, b Backend) {
	t.Helper()
	t.Run("Store", func(t *testing.T) { runStoreChecks(t, b) })
	t.Run("Presign", func(t *testing.T) { runPresignChecks(t, b) })
	t.Run("Commit", func(t *testing.T) { runCommitChecks(t, b) })
	for _, v := range b.Public {
		t.Run("PublicEndpoint/"+v.Name, func(t *testing.T) { runPublicChecks(t, b, v) })
	}
}

// suite is one run's store, key prefix and cleanup.
type suite struct {
	t      *testing.T
	b      Backend
	store  storage.Store
	prefix string
	client *http.Client
}

func newSuite(t *testing.T, b Backend, store storage.Store, client *http.Client) *suite {
	t.Helper()
	if client == nil {
		client = b.HTTPClient
	}
	if client == nil {
		client = defaultClient()
	}
	var nonce [6]byte
	_, _ = rand.Read(nonce[:])
	s := &suite{
		t:      t,
		b:      b,
		store:  store,
		prefix: fmt.Sprintf("kurra-conformance/%d-%s/", time.Now().Unix(), hex.EncodeToString(nonce[:])),
		client: client,
	}
	t.Cleanup(s.cleanup)
	return s
}

func defaultClient() *http.Client {
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// cleanup removes everything under the run's prefix. It runs with a fresh
// context: the test's own is already cancelled by then.
func (s *suite) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if ps, ok := s.store.(storage.PrefixStore); ok {
		if _, err := ps.DeletePrefix(ctx, s.prefix); err != nil {
			s.t.Logf("cleanup: delete prefix %s: %v", s.prefix, err)
		}
	}
}

// put stores data under a key of the run, which cleanup removes.
func (s *suite) put(name string, data []byte) string {
	s.t.Helper()
	key := s.prefix + name
	if _, err := s.store.Put(context.Background(), key, bytes.NewReader(data)); err != nil {
		s.t.Fatalf("Put %s: %v", key, err)
	}
	s.t.Cleanup(func() { _ = s.store.Delete(context.Background(), key) })
	return key
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random bytes: %v", err)
	}
	return b
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// response is a fetched presigned URL.
type response struct {
	status int
	header http.Header
	body   []byte
}

// s3Code is the <Code> of an S3 XML error body, "" when there is none.
func (r response) s3Code() string {
	var e struct {
		Code string `xml:"Code"`
	}
	if xml.Unmarshal(r.body, &e) != nil {
		return ""
	}
	return e.Code
}

func (r response) String() string {
	body := string(r.body)
	if len(body) > 200 {
		body = body[:200] + "..."
	}
	return fmt.Sprintf("HTTP %d %q", r.status, body)
}

// fetch sends one request to rawURL. host, when set, replaces the Host
// header; header adds request headers.
func (s *suite) fetch(method, rawURL, host string, header map[string]string) response {
	return s.fetchWith(s.client, method, rawURL, host, header)
}

func (s *suite) fetchWith(client *http.Client, method, rawURL, host string, header map[string]string) response {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		s.t.Fatalf("build %s request: %v", method, err)
	}
	if host != "" {
		req.Host = host
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		// Never print the URL: it is a bearer credential.
		s.t.Fatalf("%s presigned URL: %v", method, sanitise(err, rawURL))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("read %s response: %v", method, err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: body}
}

func sanitise(err error, rawURL string) string {
	return strings.ReplaceAll(err.Error(), rawURL, "<presigned url>")
}

func (s *suite) presigner() storage.Presigner {
	s.t.Helper()
	p, ok := storage.PresignerOf(s.store)
	if !ok {
		s.t.Skip("the store does not presign")
	}
	return p
}

func (s *suite) presign(key string, opts storage.PresignOptions) storage.Presigned {
	s.t.Helper()
	p, err := s.presigner().PresignGet(context.Background(), key, opts)
	if err != nil {
		s.t.Fatalf("PresignGet: %v", err)
	}
	return p
}

// flag reports whether a behaviour is expected. When it is not, the test
// logs the difference and carries on probing, so a backend that gets
// better is noticed.
func (s *suite) flag(expected bool, difference string) bool {
	s.t.Helper()
	if !expected {
		s.t.Logf("KNOWN DIFFERENCE on %s: %s", s.b.Name, difference)
	}
	return expected
}

func runStoreChecks(t *testing.T, b Backend) {
	s := newSuite(t, b, b.NewStore(t), nil)
	ctx := context.Background()
	stater, hasStat := s.store.(storage.Stater)

	t.Run("missing key is not found", func(t *testing.T) {
		s.t = t
		key := s.prefix + "missing"
		// A backend that answers 403 for an absent key (AWS without
		// s3:ListBucket) is not supported: the bucket policy kurra
		// generates grants s3:ListBucket, which makes S3 answer 404.
		if ok, err := s.store.Exists(ctx, key); err != nil || ok {
			t.Fatalf("Exists(missing) = %v, %v; want false, nil", ok, err)
		}
		if _, err := s.store.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get(missing) err = %v, want storage.ErrNotFound", err)
		}
		if hasStat {
			if _, err := stater.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Stat(missing) err = %v, want storage.ErrNotFound", err)
			}
		}
		if err := s.store.Delete(ctx, key); err != nil {
			t.Fatalf("Delete(missing): %v", err)
		}
	})

	t.Run("put get round trip", func(t *testing.T) {
		s.t = t
		data := randomBytes(t, 64<<10)
		key := s.prefix + "round-trip.bin"
		t.Cleanup(func() { _ = s.store.Delete(context.Background(), key) })

		n, err := s.store.Put(ctx, key, bytes.NewReader(data))
		if err != nil || n != int64(len(data)) {
			t.Fatalf("Put = %d, %v; want %d, nil", n, err, len(data))
		}
		if ok, err := s.store.Exists(ctx, key); err != nil || !ok {
			t.Fatalf("Exists = %v, %v; want true, nil", ok, err)
		}
		rc, err := s.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Get returned %d bytes (err %v), want the %d bytes written", len(got), err, len(data))
		}
		if hasStat {
			info, err := stater.Stat(ctx, key)
			if err != nil {
				t.Fatalf("Stat: %v", err)
			}
			if info.Size != int64(len(data)) || info.ETag == "" || info.LastModified.IsZero() {
				t.Fatalf("Stat = %+v, want size %d with an ETag and LastModified", info, len(data))
			}
		}

		// Overwriting replaces the content.
		if _, err := s.store.Put(ctx, key, strings.NewReader("second")); err != nil {
			t.Fatalf("Put (overwrite): %v", err)
		}
		rc, err = s.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get after overwrite: %v", err)
		}
		got, _ = io.ReadAll(rc)
		_ = rc.Close()
		if string(got) != "second" {
			t.Fatalf("Get after overwrite = %q, want %q", got, "second")
		}

		if err := s.store.Delete(ctx, key); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if ok, err := s.store.Exists(ctx, key); err != nil || ok {
			t.Fatalf("Exists after Delete = %v, %v; want false, nil", ok, err)
		}
		if _, err := s.store.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get after Delete err = %v, want storage.ErrNotFound", err)
		}
	})

	t.Run("empty object", func(t *testing.T) {
		s.t = t
		key := s.put("empty", nil)
		if ok, err := s.store.Exists(ctx, key); err != nil || !ok {
			t.Fatalf("Exists = %v, %v; want true, nil", ok, err)
		}
		rc, err := s.store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if len(got) != 0 {
			t.Fatalf("Get returned %d bytes, want 0", len(got))
		}
	})

	t.Run("bucket check", func(t *testing.T) {
		checker, ok := s.store.(storage.BucketChecker)
		if !ok {
			t.Skip("the store does not implement storage.BucketChecker")
		}
		if err := checker.BucketExists(ctx); err != nil {
			t.Fatalf("BucketExists: %v", err)
		}
	})

	t.Run("prefix operations", func(t *testing.T) {
		s.t = t
		ps, ok := s.store.(storage.PrefixStore)
		if !ok {
			t.Skip("the store does not implement storage.PrefixStore")
		}
		dir := s.prefix + "list/"
		var want []string
		for i := 0; i < 5; i++ {
			want = append(want, s.put(fmt.Sprintf("list/obj-%d", i), []byte("x")))
		}
		// A key that shares the prefix's leading bytes but not the prefix
		// itself (no trailing slash) must not be listed or deleted.
		sibling := s.put("list-sibling", []byte("x"))

		if _, err := ps.ListPrefix(ctx, "", "", 0); !errors.Is(err, storage.ErrEmptyPrefix) {
			t.Fatalf("ListPrefix(empty) err = %v, want storage.ErrEmptyPrefix", err)
		}
		if _, err := ps.DeletePrefix(ctx, ""); !errors.Is(err, storage.ErrEmptyPrefix) {
			t.Fatalf("DeletePrefix(empty) err = %v, want storage.ErrEmptyPrefix", err)
		}

		var got []string
		cursor := ""
		pages := 0
		for {
			page, err := ps.ListPrefix(ctx, dir, cursor, 2)
			if err != nil {
				t.Fatalf("ListPrefix: %v", err)
			}
			pages++
			if len(page.Objects) > 2 {
				t.Fatalf("page of %d objects, limit was 2", len(page.Objects))
			}
			for _, o := range page.Objects {
				got = append(got, o.Key)
				if o.Size != 1 {
					t.Fatalf("listed %s with size %d, want 1", o.Key, o.Size)
				}
				// Staging cleanup ages objects by it.
				if o.LastModified.IsZero() {
					t.Fatalf("listed %s without a LastModified", o.Key)
				}
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		if pages < 3 {
			t.Fatalf("listing 5 keys with limit 2 took %d pages, want at least 3", pages)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("listed %v, want %v in ascending key order", got, want)
		}

		n, err := ps.DeletePrefix(ctx, dir)
		if err != nil || n != len(want) {
			t.Fatalf("DeletePrefix = %d, %v; want %d, nil", n, err, len(want))
		}
		for _, k := range want {
			if ok, _ := s.store.Exists(ctx, k); ok {
				t.Fatalf("%s survived DeletePrefix", k)
			}
		}
		if ok, _ := s.store.Exists(ctx, sibling); !ok {
			t.Fatal("DeletePrefix removed a key outside the prefix")
		}
		if n, err := ps.DeletePrefix(ctx, dir); err != nil || n != 0 {
			t.Fatalf("DeletePrefix of an empty prefix = %d, %v; want 0, nil", n, err)
		}
	})
}

func runPresignChecks(t *testing.T, b Backend) {
	s := newSuite(t, b, b.NewStore(t), nil)
	s.presigner() // skips the whole group when the store cannot presign
	ctx := context.Background()

	t.Run("metadata", func(t *testing.T) {
		s.t = t
		key := s.put("meta.bin", []byte("meta"))

		before := time.Now()
		p := s.presign(key, storage.PresignOptions{TTL: 5 * time.Minute})
		u, err := url.Parse(p.URL)
		if err != nil || u.Host == "" {
			t.Fatalf("presigned URL has no host: %v", err)
		}
		if p.Host == "" || p.Host != u.Host {
			t.Fatalf("Presigned.Host = %q, URL host = %q; want them equal and non-empty", p.Host, u.Host)
		}
		want := before.Add(5 * time.Minute)
		if p.ExpiresAt.Before(want.Add(-5*time.Second)) || p.ExpiresAt.After(want.Add(5*time.Second)) {
			t.Fatalf("ExpiresAt = %v, want about %v", p.ExpiresAt, want)
		}

		def := s.presign(key, storage.PresignOptions{})
		if !def.ExpiresAt.After(before) {
			t.Fatalf("a zero TTL gave ExpiresAt %v, want a time in the future", def.ExpiresAt)
		}
		// The key may not exist: presigning is local and does not check.
		if _, err := s.presigner().PresignGet(ctx, s.prefix+"never-written", storage.PresignOptions{TTL: time.Minute}); err != nil {
			t.Fatalf("PresignGet of an absent key: %v", err)
		}
	})

	if !b.Caps.ServesURLs {
		t.Log("this backend's presigned URLs are not fetchable: only the metadata checks run")
		return
	}

	data := randomBytes(t, 256<<10)
	key := s.put("object.json", data)

	t.Run("download matches sha256", func(t *testing.T) {
		s.t = t
		p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
		r := s.fetch(http.MethodGet, p.URL, "", nil)
		if r.status != http.StatusOK {
			t.Fatalf("GET = %s, want 200", r)
		}
		if sum(r.body) != sum(data) {
			t.Fatalf("downloaded sha256 %s, want %s (%d bytes, want %d)", sum(r.body), sum(data), len(r.body), len(data))
		}
		got := r.header.Get("Content-Type")
		if s.flag(b.Caps.ContentTypeFromKey, "an object does not come back with the media type of its key's extension") {
			if got != storage.ContentTypeFor(key) {
				t.Fatalf("Content-Type = %q, want %q", got, storage.ContentTypeFor(key))
			}
		} else {
			t.Logf("Content-Type of a .json object was %q", got)
		}
	})

	t.Run("missing key answers 404", func(t *testing.T) {
		s.t = t
		p := s.presign(s.prefix+"no-such-object", storage.PresignOptions{TTL: time.Minute})
		r := s.fetch(http.MethodGet, p.URL, "", nil)
		// AWS answers 403 here when the credentials lack s3:ListBucket; the
		// bucket policy kurra generates grants it, so 404 is the contract.
		if r.status != http.StatusNotFound || r.s3Code() != "NoSuchKey" {
			t.Fatalf("GET of an absent key = %s, want 404 NoSuchKey", r)
		}
	})

	t.Run("signature covers the key", func(t *testing.T) {
		s.t = t
		other := s.put("other.json", []byte("other"))
		p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
		u, _ := url.Parse(p.URL)
		o, _ := url.Parse(s.presign(other, storage.PresignOptions{TTL: time.Minute}).URL)
		u.Path, u.RawPath = o.Path, o.RawPath
		r := s.fetch(http.MethodGet, u.String(), "", nil)
		if r.status != http.StatusForbidden {
			t.Fatalf("GET of another key with this key's signature = %s, want 403", r)
		}
	})

	t.Run("HEAD on a GET URL fails", func(t *testing.T) {
		s.t = t
		p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
		r := s.fetch(http.MethodHead, p.URL, "", nil)
		if s.flag(b.Caps.HeadRejected, "a HEAD sent to a GET-signed URL is not refused") {
			if r.status != http.StatusForbidden {
				t.Fatalf("HEAD on a GET-signed URL = %s, want 403", r)
			}
		} else {
			t.Logf("HEAD on a GET-signed URL answered %d", r.status)
		}
	})

	t.Run("range", func(t *testing.T) {
		s.t = t
		p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
		r := s.fetch(http.MethodGet, p.URL, "", map[string]string{"Range": "bytes=100-199"})
		if s.flag(b.Caps.Range, "a Range on a presigned GET is not honoured") {
			if r.status != http.StatusPartialContent {
				t.Fatalf("ranged GET = %s, want 206", r)
			}
			if !bytes.Equal(r.body, data[100:200]) {
				t.Fatalf("ranged GET returned %d bytes that differ from data[100:200]", len(r.body))
			}
			wantRange := fmt.Sprintf("bytes 100-199/%d", len(data))
			if got := r.header.Get("Content-Range"); got != wantRange {
				t.Fatalf("Content-Range = %q, want %q", got, wantRange)
			}
		} else {
			t.Logf("ranged GET answered %d with %d bytes", r.status, len(r.body))
		}
	})

	t.Run("response overrides", func(t *testing.T) {
		s.t = t
		const (
			wantType = "text/plain; charset=utf-8"
			wantDisp = `attachment; filename="renamed.txt"`
		)
		p := s.presign(key, storage.PresignOptions{
			TTL:                        time.Minute,
			ResponseContentType:        wantType,
			ResponseContentDisposition: wantDisp,
		})
		r := s.fetch(http.MethodGet, p.URL, "", nil)
		if r.status != http.StatusOK {
			t.Fatalf("GET with response overrides = %s, want 200", r)
		}
		if sum(r.body) != sum(data) {
			t.Fatal("body changed when response overrides were signed in")
		}
		gotType, gotDisp := r.header.Get("Content-Type"), r.header.Get("Content-Disposition")
		honoured := gotType == wantType && gotDisp == wantDisp
		if s.flag(b.Caps.ResponseOverrides, "response-content-type / response-content-disposition signed into the URL are ignored") {
			if !honoured {
				t.Fatalf("Content-Type = %q, Content-Disposition = %q; want %q and %q", gotType, gotDisp, wantType, wantDisp)
			}
		} else {
			t.Logf("with overrides signed in, Content-Type = %q and Content-Disposition = %q", gotType, gotDisp)
			if honoured {
				t.Log("the overrides ARE honoured now: set Capabilities.ResponseOverrides")
			}
		}
	})

	t.Run("expiry", func(t *testing.T) {
		s.t = t
		p := s.presign(key, storage.PresignOptions{TTL: time.Second})
		if r := s.fetch(http.MethodGet, p.URL, "", nil); r.status != http.StatusOK {
			t.Fatalf("GET inside the TTL = %s, want 200", r)
		}
		time.Sleep(3 * time.Second)
		r := s.fetch(http.MethodGet, p.URL, "", nil)
		if s.flag(b.Caps.Expiry, "a URL keeps working after its TTL") {
			want := cmp.Or(b.Caps.ExpiredStatus, http.StatusForbidden)
			if r.status != want {
				t.Fatalf("GET after the TTL = %s, want %d", r, want)
			}
		} else {
			t.Logf("GET after the TTL answered %d", r.status)
		}
	})

	t.Run("URL signed for host A fails through host B", func(t *testing.T) {
		s.t = t
		p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
		// The connection still goes to the URL's own address; only the Host
		// header differs, as when a proxy rewrites it.
		r := s.fetch(http.MethodGet, p.URL, "other-host.invalid", nil)
		if s.flag(b.Caps.HostBinding, "a URL still works when its Host header is changed") {
			if r.status == http.StatusOK {
				t.Fatalf("GET with a different Host header = %s, want it refused", r)
			}
			if b.Caps.HostMismatchIsSignatureError {
				if r.status != http.StatusForbidden || r.s3Code() != "SignatureDoesNotMatch" {
					t.Fatalf("GET with a different Host header = %s, want 403 SignatureDoesNotMatch", r)
				}
			} else {
				t.Logf("a different Host header answered %s (not a signature error: the Host header also selects the bucket here)", r)
			}
		} else {
			t.Logf("a different Host header answered %d", r.status)
		}
	})
}

func runPublicChecks(t *testing.T, b Backend, v PublicVariant) {
	store, client := v.NewStore(t)
	s := newSuite(t, b, store, client)
	s.presigner()
	if !b.Caps.ServesURLs {
		t.Skip("the backend's presigned URLs are not fetchable")
	}
	data := randomBytes(t, 32<<10)
	key := s.put("public.bin", data)

	p := s.presign(key, storage.PresignOptions{TTL: time.Minute})
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatalf("parse presigned URL: %v", err)
	}
	if p.Host != u.Host {
		t.Fatalf("Presigned.Host = %q, URL host = %q; want the public endpoint's host in both", p.Host, u.Host)
	}

	// The store itself still talks to the endpoint, not the public address.
	if rc, err := s.store.Get(context.Background(), key); err != nil {
		t.Fatalf("Get through the store's own endpoint: %v", err)
	} else {
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(got, data) {
			t.Fatal("Get through the store's own endpoint returned other bytes")
		}
	}

	r := s.fetch(http.MethodGet, p.URL, "", nil)
	if v.PreservesHost {
		if r.status != http.StatusOK || sum(r.body) != sum(data) {
			t.Fatalf("GET through a public endpoint that preserves Host = %s, want 200 with the object's bytes", r)
		}
		return
	}
	if r.status != http.StatusForbidden || r.s3Code() != "SignatureDoesNotMatch" {
		t.Fatalf("GET through a public endpoint that rewrites Host = %s, want 403 SignatureDoesNotMatch", r)
	}
}
