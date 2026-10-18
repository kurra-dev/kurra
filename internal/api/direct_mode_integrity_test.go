package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/settings"
)

// In direct fetch mode the upstream body is streamed to the client while it is
// hashed, so a cargo cksum mismatch only surfaces at EOF — after the status and
// leading bytes are already on the wire (see TestGatewayFetch_ExpectedSHA256,
// where direct mode surfaces the mismatch only while reading).
//
// The client must not receive bytes that failed the protocol checksum as a
// complete, well-formed download: streamFetched aborts the connection
// (http.ErrAbortHandler) rather than logging and returning a clean response,
// the way TestCargoDownload_CksumMismatchIs502AndNotCached guarantees 502 for
// cache-first mode. Regression guard for the 2026-10-18 security audit
// Finding 5.
func TestCargoDownload_DirectModeCksumMismatchIsNotServedAsSuccess(t *testing.T) {
	sum := sha256.Sum256([]byte("genuine crate"))
	tampered := []byte("tampered crate")
	deps, _, mirror := cargoIntegrityFixture(t, hex.EncodeToString(sum[:]), tampered)
	deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{settings.KeyFetchMode: "direct"}}

	rec := httptest.NewRecorder()
	aborted := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				if r == http.ErrAbortHandler {
					aborted = true
					return
				}
				panic(r)
			}
		}()
		c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/cargo/crates/api/v1/crates/foo/1.0.0/download", nil))
		c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
		withTestPrincipal(c)
		c.Set(registryContextKey, mirror)
		callHandler(c, cargoHandler(deps))
	}()

	if !aborted && rec.Code == http.StatusOK && rec.Body.String() == string(tampered) {
		t.Fatalf("direct mode served a clean 200 carrying bytes that failed the cksum check "+
			"(status=%d, body=%q): the integrity mismatch must abort the response, not just be logged",
			rec.Code, rec.Body.String())
	}
}
