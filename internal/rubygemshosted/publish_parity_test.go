package rubygemshosted_test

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

// A hosted RubyGems registry asks governance once per accepted push and
// honours the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	router := e.router()

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.RubyGems,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fake.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			gem := buildGem(t, gemOpts{version: version, payload: "payload-" + strconv.Itoa(n)})
			sum := sha256.Sum256(gem)
			return hostedparity.PublishResult{
				Rec: push(router, hostedURL, gem),
				Want: hostedparity.PublishWant{
					Name: "kurra-test", Version: version, Size: int64(len(gem)), Digest: hex.EncodeToString(sum[:]),
				},
			}
		},
	})
}
