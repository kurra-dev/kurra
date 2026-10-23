package npmhosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/registries"
)

// versionCount is how many versions the store holds, of any state.
func (f *fakeNpmPackageStore) versionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, versions := range f.versions {
		n += len(versions)
	}
	return n
}

// A hosted npm registry asks governance once per accepted publish and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	env := newNpmEnv(t)
	fx := hostedparity.Install(env.deps.Gateway)
	handler := env.deps.NpmHosted.(*npmhosted.Handler)
	handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	handler.Governance = gov
	router := api.NewRouter(env.deps)

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.NPM,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { handler.Governance = g },
		Stored:        env.packages.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			tarball := "tarball-bytes-" + strconv.Itoa(n)
			sum := sha256.Sum256([]byte(tarball))
			return hostedparity.PublishResult{
				Rec: doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", version, tarball)),
				Want: hostedparity.PublishWant{
					Name: "left-pad", Version: version, Size: int64(len(tarball)), Digest: hex.EncodeToString(sum[:]),
				},
			}
		},
	})
}
