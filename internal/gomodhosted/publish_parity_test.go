package gomodhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// versionCount is how many versions the store holds, of any state.
func (f *fakeStore) versionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, versions := range f.versions {
		n += len(versions)
	}
	return n
}

// A hosted Go registry asks governance once per accepted upload and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	router := e.router()
	const module = "example.com/acme/foo"

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Go,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fake.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "v1.0." + strconv.Itoa(n)
			zip := buildModuleZip(t, module, version)
			sum := sha256.Sum256(zip)
			return hostedparity.PublishResult{
				Rec: e.upload(t, router, e.hosted, module, version, zip),
				Want: hostedparity.PublishWant{
					Name: module, Version: version, Size: int64(len(zip)), Digest: hex.EncodeToString(sum[:]),
				},
			}
		},
	})
}
