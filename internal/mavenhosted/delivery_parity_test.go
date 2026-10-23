package mavenhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted Maven registry serves its jars like every hosted ecosystem does: a
// 307 to storage in redirect mode, the bytes otherwise, and its POMs and
// generated metadata always streamed.
func TestHostedDeliveryParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	e.handler.Governance = nil
	router := e.router()
	deployRelease(t, router, "1.0.0")
	jar := []byte("jar-1.0.0")
	sum := sha256.Sum256(jar)

	hostedparity.Run(t, &hostedparity.Rig{
		Fixture:   fx,
		Ecosystem: string(registries.Maven),
		Do: hostedparity.Sender(router, hostedURL, func(r *http.Request) {
			r.SetBasicAuth("ci", tokenA)
		}),
		Artifact: "/" + filePath("1.0.0", "billing-1.0.0.jar"),
		Body:     jar,
		Key:      mavenpackage.BlobKey(e.hosted, hex.EncodeToString(sum[:])),
		Metadata: []string{"/" + gaDir + "maven-metadata.xml", "/" + filePath("1.0.0", "billing-1.0.0.pom")},
	})
}
