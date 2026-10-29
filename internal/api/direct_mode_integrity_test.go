package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
)

// bytesThenError yields some bytes and then fails, as a direct-mode body does
// when a verdict surfaces at EOF after the leading bytes are on the wire.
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

// A direct-mode refusal that is not an integrity mismatch — a blocklist hit or
// a signature/attestation policy refusal, all verified at EOF — must abort the
// response too, not just an ErrIntegrity. Before the fix streamFetched aborted
// only on ErrIntegrity, so an ErrArtifactBlocked streamed as a clean 200.
// Regression guard for the 2026-10-19c security audit Finding 12.
func TestStreamFetched_AnyEOFRefusalAbortsNotOnlyIntegrity(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	r := &bytesThenError{body: []byte("leading bytes"), err: &cache.ErrArtifactBlocked{}}

	streamFetched(c, Deps{}, auth.Principal{}, registry.Artifact{Ecosystem: "npm"}, r, cache.Delivery{Direct: true})

	if !c.GetBool(abortConnectionKey) {
		t.Fatal("a direct-mode ErrArtifactBlocked at EOF was served as a clean response, not aborted")
	}
}

// In direct fetch mode the upstream body is streamed to the client while it is
// hashed, so a cargo cksum mismatch only surfaces at EOF — after the status and
// leading bytes are already on the wire (see TestGatewayFetch_ExpectedSHA256,
// where direct mode surfaces the mismatch only while reading).
//
// The client must not receive bytes that failed the protocol checksum as a
// complete, well-formed download: streamFetched marks the connection for
// abort rather than logging and returning a clean response, the way
// TestCargoDownload_CksumMismatchIs502AndNotCached guarantees 502 for
// cache-first mode. TestCargoDownload_DirectModeMismatchAbortsThroughTheEngine
// covers the abort reaching the client.
func TestCargoDownload_DirectModeCksumMismatchIsNotServedAsSuccess(t *testing.T) {
	sum := sha256.Sum256([]byte("genuine crate"))
	tampered := []byte("tampered crate")
	deps, _, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), tampered)
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{settings.KeyFetchMode: "direct"}}

	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/crates/api/v1/crates/foo/1.0.0/download", nil))
	c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
	withTestPrincipal(c)
	c.Set(registryContextKey, mirror)
	callHandler(c, cargoHandler(deps))

	if !c.GetBool(abortConnectionKey) && rec.Code == http.StatusOK && rec.Body.String() == string(tampered) {
		t.Fatalf("direct mode served a clean 200 carrying bytes that failed the cksum check "+
			"(status=%d, body=%q): the integrity mismatch must abort the response, not just be logged",
			rec.Code, rec.Body.String())
	}
}
