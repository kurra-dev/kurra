package apthosted_test

import (
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted apt registry asks governance once per accepted upload and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Apt,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			data := deb{name: "hello", version: version, arch: "amd64"}.bytes()
			return hostedparity.PublishResult{
				Rec: e.upload(t, e.hosted, uploadForm{data: data, suite: "stable"}),
				Want: hostedparity.PublishWant{
					Name: "hello", Version: version + "/amd64", Size: int64(len(data)), Digest: sha256Hex(data),
				},
			}
		},
	})
}
