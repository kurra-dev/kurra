package pypihosted_test

import (
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
)

// fileCount is how many files the store holds, of any state.
func (f *fakeStore) fileCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, files := range f.files {
		n += len(files)
	}
	return n
}

// A hosted PyPI registry asks governance once per accepted upload and honours
// the answer.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.deps.Gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	router := e.router()

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.PyPI,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.packages.fileCount,
		// refuseUpload audits every refusal, a 503 included, as refused.
		UnavailableOutcome: hosted.OutcomeRefused,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			spec := uploadSpec{version: "1.0." + strconv.Itoa(n), content: []byte("content-" + strconv.Itoa(n))}.filled()
			sha, _, _ := digests(spec.content)
			return hostedparity.PublishResult{
				Rec: upload(t, router, spec),
				Want: hostedparity.PublishWant{
					Name: "my-package", Version: spec.version, Size: int64(len(spec.content)), File: spec.filename, Digest: sha,
				},
			}
		},
	})
}
