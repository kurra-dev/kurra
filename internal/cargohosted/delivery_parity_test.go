package cargohosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
)

// A hosted Cargo registry serves its .crate downloads like every hosted
// ecosystem does: a 307 to storage in redirect mode, the bytes otherwise, and
// its index always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	crate := []byte("crate-bytes-for-delivery")
	mustPublish(t, router, publishSpec{meta: meta("my-crate", "1.0.0"), crate: crate})
	sum := sha256.Sum256(crate)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.Cargo,
		// cargo sends the raw token, with no scheme.
		Do:       hostedparity.Sender(router, hostedURL, func(r *http.Request) { r.Header.Set("Authorization", "kurra_test") }),
		Artifact: "/api/v1/crates/my-crate/1.0.0/download",
		Body:     crate,
		Key:      cargopackage.BlobKey(hostedID, hex.EncodeToString(sum[:])),
		Metadata: []string{"/my/-c/my-crate", "/config.json"},
	})
}
