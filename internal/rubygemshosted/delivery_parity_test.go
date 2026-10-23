package rubygemshosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// A hosted RubyGems registry serves its gems like every hosted ecosystem
// does: a 307 to storage in redirect mode, the bytes otherwise, and its
// index documents always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	gem := fixture(t)
	mustPush(t, router, gem)
	sum := sha256.Sum256(gem)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: string(registries.RubyGems),
		Do: hostedparity.Sender(router, hostedURL, func(r *http.Request) {
			r.Header.Set("Authorization", "kurra_test")
		}),
		Artifact: "/gems/kurra-test-1.0.0.gem",
		Body:     gem,
		Key:      rubygemspackage.BlobKey(hostedID, hex.EncodeToString(sum[:])),
		Metadata: []string{"/info/kurra-test", "/versions"},
	})
}
