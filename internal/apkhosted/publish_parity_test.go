package apkhosted_test

import (
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// A hosted apk registry asks governance once per accepted upload and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Apk,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0-r" + strconv.Itoa(n)
			p := pkg{name: "hello", version: version, arch: "x86_64"}
			data := p.bytes()
			return hostedparity.PublishResult{
				Rec: e.upload(t, e.hosted, uploadForm{data: data, filename: p.filename(), branch: branch}),
				Want: hostedparity.PublishWant{
					Name: "hello", Version: version + "/x86_64", Size: int64(len(data)), Digest: sha256Hex(data),
				},
			}
		},
	})
}
