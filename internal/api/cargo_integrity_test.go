package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	cargoreg "github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// cargoIntegrityFixture serves a sparse-index line for "foo" 1.0.0 carrying
// cksum, an index config.json announcing the same server as the download
// location, and crateBytes at the download path.
func cargoIntegrityFixture(t *testing.T, cksum string, crateBytes []byte) (Deps, *memstore.Store, registries.Registry) {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"` + srv.URL + `/crates"}`))
		case "/3/f/foo":
			line := fmt.Sprintf(`{"name":"foo","vers":"0.9.0","cksum":"%s","deps":[],"features":{},"yanked":false}`+"\n"+
				`{"name":"foo","vers":"1.0.0","cksum":"%s","deps":[],"features":{},"yanked":false}`+"\n", "ff", cksum)
			_, _ = w.Write([]byte(line))
		case "/crates/foo/1.0.0/download":
			_, _ = w.Write(crateBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reg := registry.NewManager()
	reg.Register(cargoreg.New())
	store := memstore.New()
	mirror := registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: registries.Cargo, Kind: registries.KindMirror, Slug: "crates",
		Addressing: registries.AddressingPath, UpstreamURL: srv.URL,
	}
	return Deps{Registry: reg, Gateway: cache.New(reg, storagetest.Shared{Store: store}), Usage: &usagetest.Store{}}, store, mirror
}

func getCargoCrate(deps Deps, mirror registries.Registry) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/crates/api/v1/crates/foo/1.0.0/download", nil))
	c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
	withTestPrincipal(c)
	c.Set(registryContextKey, mirror)
	callHandler(c, cargoHandler(deps))
	return rec
}

// A .crate whose sha256 differs from the index cksum is 502 and
// never stored.
func TestCargoDownload_CksumMismatchIs502AndNotCached(t *testing.T) {
	sum := sha256.Sum256([]byte("genuine crate"))
	deps, store, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), []byte("tampered crate"))

	rec := getCargoCrate(deps, mirror)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects stored after a cksum mismatch, want 0", n)
	}
}

func TestCargoDownload_CksumMatchIsCached(t *testing.T) {
	body := []byte("genuine crate")
	sum := sha256.Sum256(body)
	deps, store, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), body)

	for i := 0; i < 2; i++ {
		rec := getCargoCrate(deps, mirror)
		if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
			t.Fatalf("request %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
		}
	}
	if n := store.Len(); n != 1 {
		t.Fatalf("%d objects stored, want 1", n)
	}
}

// No cksum for the version in the index: unchanged cache-through behaviour.
func TestCargoDownload_NoCksumUnchanged(t *testing.T) {
	deps, store, mirror := cargoIntegrityFixture(t, "", []byte("any bytes"))

	rec := getCargoCrate(deps, mirror)
	if rec.Code != http.StatusOK || rec.Body.String() != "any bytes" {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if n := store.Len(); n != 1 {
		t.Fatalf("%d objects stored, want 1", n)
	}
}
