package gomodhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted Go registry serves its module zips like every hosted ecosystem
// does: a 307 to storage in redirect mode, the bytes otherwise, and its .info
// and .mod documents always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	zip := buildModuleZip(t, "example.com/acme/foo", "v1.0.0")
	e.mustUpload(t, router, "example.com/acme/foo", "v1.0.0", zip)
	sum := sha256.Sum256(zip)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: string(registries.Go),
		Do:        hostedparity.Sender(router, goPath(hostedSlug, ""), hostedparity.Bearer("kurra_test")),
		Artifact:  "example.com/acme/foo/@v/v1.0.0.zip",
		Body:      zip,
		Key:       gomodpackage.BlobKey(hostedID, hex.EncodeToString(sum[:])),
		Metadata:  []string{"example.com/acme/foo/@v/v1.0.0.info", "example.com/acme/foo/@v/v1.0.0.mod"},
	})
}
