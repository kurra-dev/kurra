package terraformhosted_test

import (
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// versionCount is how many module versions the store holds, of any state.
func (f *fakeStore) versionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, versions := range f.versions {
		n += len(versions)
	}
	return n
}

// versionCount is how many provider versions the store holds, of any state.
func (f *fakeProviders) versionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, versions := range f.versions {
		n += len(versions)
	}
	return n
}

// A hosted Terraform registry asks governance once per accepted module upload
// and honours the answer.
func TestHostedPublishParity_Module(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Terraform,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fake.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.0." + strconv.Itoa(n)
			archive := moduleArchive(t, "parity-"+strconv.Itoa(n))
			return hostedparity.PublishResult{
				Rec: e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, version, archive),
				Want: hostedparity.PublishWant{
					Name: terraformpackage.ModuleName(nsAcme, modVPC, sysAWS), Version: version,
					Size: int64(len(archive)), File: "module.tar.gz", Digest: sha256Hex(archive),
				},
			}
		},
	})
}

// A hosted Terraform registry asks governance once per accepted provider
// upload and honours the answer.
func TestHostedPublishParity_Provider(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov
	s := newSigner(t, "release")
	e.registerKey(t, e.hosted.ID, s)

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.Terraform,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Stored:        e.fakeProv.versionCount,
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			version := "1.2." + strconv.Itoa(n)
			r := newRelease(t, s, "random", version, "linux_amd64", "darwin_arm64")
			var total int64
			for _, z := range r.zips {
				total += int64(len(z.data))
			}
			return hostedparity.PublishResult{
				Rec: e.uploadProvider(t, e.hosted.ID, nsAcme, r, ""),
				Want: hostedparity.PublishWant{
					Name: terraformpackage.ProviderName(nsAcme, "random"), Version: version,
					Size: total, File: "terraform-provider-random_" + version + "_SHA256SUMS", Digest: sha256Hex(r.shasums),
				},
			}
		},
	})
}
