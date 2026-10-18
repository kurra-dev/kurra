package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
)

// The reserved-name check must judge the bytes that are cached and served,
// not an earlier, separate read of the package: an upstream that answers the
// control-file peek with an allowed package and the fetch that follows with a
// reserved one (the index listing the reserved one's hash) must be refused.
func TestAptMirrorDeny_JudgesTheBytesItServes(t *testing.T) {
	env, _ := aptDenyEnv(t, "acme-agent")
	benign := []byte(env.a.body(aptBashDeb))
	reserved := debfiletest.Build(debfiletest.Options{Package: "acme-agent", Version: "5.2"})
	sum := sha256.Sum256(reserved)
	aptListBash(env.a, hex.EncodeToString(sum[:]))

	var n atomic.Int32
	inner := env.a.srv.Config.Handler
	env.a.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/") == aptBashDeb {
			if n.Add(1) == 1 {
				env.a.set(aptBashDeb, benign)
			} else {
				env.a.set(aptBashDeb, reserved)
			}
		}
		inner.ServeHTTP(w, r)
	})

	rec := env.get("/apt/mirror-a/" + aptBashDeb)

	if rec.Code == http.StatusOK && rec.Body.String() == string(reserved) {
		t.Fatalf("served a package whose control file names the reserved acme-agent (upstream requests %d)", n.Load())
	}
}
