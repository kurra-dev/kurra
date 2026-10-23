package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	rubygemsreg "github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// rubygemsIntegrityFixture serves the compact-index info for "my-gem" (a
// hyphenated name, so the filename split is ambiguous) with checksum for
// 1.0.0 and for 1.0.0-java, and gemBytes at the download path.
func rubygemsIntegrityFixture(t *testing.T, checksum string, gemBytes []byte) (Deps, *memstore.Store, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/info/my-gem":
			_, _ = fmt.Fprintf(w, "---\n0.9.0 |checksum:ff,ruby:>= 2.0\n1.0.0 rack:>= 1|%s,ruby:>= 2.0\n1.0.0-java |checksum:ee\n", checksumField(checksum))
		case "/gems/my-gem-1.0.0.gem":
			_, _ = w.Write(gemBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg := registry.NewManager()
	reg.Register(rubygemsreg.New())
	store := memstore.New()
	return Deps{Registry: reg, Gateway: cache.New(reg, storagetest.Shared{Store: store}), Usage: &usagetest.Store{}, UpstreamHTTPClient: srv.Client()}, store, srv.URL
}

func checksumField(sum string) string {
	if sum == "" {
		return "ruby:>= 2.0"
	}
	return "checksum:" + sum
}

func getGem(deps Deps, upstreamURL, filename string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/rubygems/rubygems/gems/"+filename, nil))
	c.Params = gin.Params{{Key: "filename", Value: filename}}
	withTestPrincipal(c)
	c.Set(registryContextKey, registries.Registry{
		ID: "reg-1", TenantID: "t1", Ecosystem: registries.RubyGems, Kind: registries.KindMirror, Slug: "rubygems", Addressing: registries.AddressingPath, UpstreamURL: upstreamURL,
	})
	callHandler(c, rubygemsGemFileHandler(deps))
	return rec
}

// A .gem that doesn't hash to the compact-index checksum is 502
// and never stored.
func TestRubygemsGemFile_ChecksumMismatchIs502AndNotCached(t *testing.T) {
	deps, store, upstream := rubygemsIntegrityFixture(t, sha256Hex("genuine gem"), []byte("tampered gem"))

	rec := getGem(deps, upstream, "my-gem-1.0.0.gem")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects stored after a checksum mismatch, want 0", n)
	}
}

func TestRubygemsGemFile_ChecksumMatchIsCached(t *testing.T) {
	body := []byte("genuine gem")
	deps, store, upstream := rubygemsIntegrityFixture(t, sha256Hex("genuine gem"), body)

	for i := 0; i < 2; i++ {
		rec := getGem(deps, upstream, "my-gem-1.0.0.gem")
		if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := store.Len(); n != 1 {
		t.Fatalf("%d objects stored, want 1", n)
	}
}

// No checksum on the line: unchanged cache-through behaviour.
func TestRubygemsGemFile_NoChecksumUnchanged(t *testing.T) {
	deps, store, upstream := rubygemsIntegrityFixture(t, "", []byte("any bytes"))

	rec := getGem(deps, upstream, "my-gem-1.0.0.gem")
	if rec.Code != http.StatusOK || rec.Body.String() != "any bytes" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if n := store.Len(); n != 1 {
		t.Fatalf("%d objects stored, want 1", n)
	}
}

func TestRubygemsChecksumFor(t *testing.T) {
	info := []byte("---\n1.0.0 |checksum:aa\n1.0.0-java |checksum:bb,ruby:>= 2\n2.0.0 a:>= 1|ruby:>= 2,checksum:cc\n")
	cases := []struct{ name, filename, want string }{
		{"gem", "gem-1.0.0.gem", "aa"},
		{"gem", "gem-1.0.0-java.gem", "bb"},
		{"gem", "gem-2.0.0.gem", "cc"},
		{"gem", "gem-3.0.0.gem", ""},
		{"gem", "other-1.0.0.gem", ""},
	}
	for _, tc := range cases {
		if got := rubygemsChecksumFor(info, tc.name, tc.filename); got != tc.want {
			t.Errorf("rubygemsChecksumFor(%q, %q) = %q, want %q", tc.name, tc.filename, got, tc.want)
		}
	}
}
