package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
)

// bytesThenError yields some bytes and then fails, as a tailed body does when
// its fill does not commit after the leading bytes are on the wire.
type bytesThenError struct {
	body []byte
	err  error
	done bool
}

func (r *bytesThenError) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(p, r.body), nil
	}
	return 0, r.err
}

// A refusal at the end of a tailed stream that is not an integrity mismatch —
// a blocklist hit or a signature/attestation policy refusal — must abort the
// response too, not just an ErrIntegrity.
func TestStreamFetched_AnyEOFRefusalAbortsNotOnlyIntegrity(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	r := &bytesThenError{body: []byte("leading bytes"), err: &cache.ErrArtifactBlocked{}}

	streamFetched(c, Deps{}, auth.Principal{}, registry.Artifact{Ecosystem: "npm"}, r, cache.Delivery{Tail: true})

	if !c.GetBool(abortConnectionKey) {
		t.Fatal("an ErrArtifactBlocked at the end of a tailed stream was served as a clean response, not aborted")
	}
}

// A tenant whose fetch_mode, or fetch_mode_overrides entry, still says direct
// is served by the fill: a crate that fails its cksum is a 502 before any of
// its bytes are sent, and nothing is stored.
func TestCargoDownload_StoredDirectModeRefusesAMismatchBeforeAnyByte(t *testing.T) {
	for name, s := range map[string]map[string]any{
		"fetch_mode":           {settings.KeyFetchMode: "direct"},
		"fetch_mode_overrides": {settings.KeyFetchModeOverrides: map[string]any{"cargo": "direct"}},
	} {
		t.Run(name, func(t *testing.T) {
			sum := sha256.Sum256([]byte("genuine crate"))
			deps, store, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), []byte("tampered crate"))
			deps.Gateway.Settings = fakeSettingsResolver{settings: s}

			rec := httptest.NewRecorder()
			c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/crates/api/v1/crates/foo/1.0.0/download", nil))
			c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
			withTestPrincipal(c)
			c.Set(registryContextKey, mirror)
			callHandler(c, cargoHandler(deps))

			if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "tampered") {
				t.Fatalf("status = %d, body = %q, want a 502 carrying none of the crate", rec.Code, rec.Body.String())
			}
			if n := store.Len(); n != 0 {
				t.Fatalf("%d objects stored after a cksum mismatch, want 0", n)
			}
		})
	}
}
