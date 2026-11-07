package nugethosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

// A hosted NuGet registry serves its .nupkg like every hosted ecosystem
// does: a 307 to storage in redirect mode, the bytes otherwise, and its
// .nuspec always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	nupkg := simple(t, "Acme.Widgets", "1.0.0")
	mustPush(t, router, nupkg)
	sum := sha256.Sum256(nupkg)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: ecosystem.NuGet,
		Do:        hostedparity.Sender(router, hostedURL, hostedparity.Bearer("kurra_test")),
		Artifact:  "/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg",
		Body:      nupkg,
		Key:       nugetpackage.BlobKey(hostedID, hex.EncodeToString(sum[:])),
		Metadata: []string{
			"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec",
			"/v3/index.json",
			"/v3-flatcontainer/acme.widgets/index.json",
			"/v3/registration/acme.widgets/index.json",
			"/v3/search?q=acme",
			"/v3/autocomplete?q=acme",
		},
	})
}
