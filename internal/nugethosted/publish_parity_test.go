package nugethosted_test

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

// A hosted NuGet registry asks governance once per accepted push and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	router := e.router()

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.NuGet,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fake.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			nupkg := simple(t, "Acme.Widgets", version)
			sum := sha256.Sum256(nupkg)
			return hostedparity.PublishResult{
				Rec: push(router, hostedURL, nupkg, t),
				Want: hostedparity.PublishWant{
					Name: "Acme.Widgets", Version: version, Size: int64(len(nupkg)), Digest: hex.EncodeToString(sum[:]),
				},
			}
		},
	})
}
