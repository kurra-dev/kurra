package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ecosystemBlocklist blocks every artifact of one ecosystem, as a governance
// override or advisory block on a hosted package does on the wire, where the
// registry's own ecosystem is checked.
type ecosystemBlocklist struct{ ecosystem string }

func (b ecosystemBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Ecosystem == b.ecosystem {
		return policy.Verdict{Decision: policy.Block}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A hosted file is governed under its registry's ecosystem, as the wire read
// governs it: a block on npm must stop the console download too.
func TestDownloadArtifact_HostedFileIsGovernedUnderItsRegistryEcosystem(t *testing.T) {
	deps, _, _, gw := hostedDownloadEnv(t)
	gw.Blocklist = ecosystemBlocklist{ecosystem: registries.NPM}
	if code, body := hostedDownload(t, deps); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("a hosted npm file blocked under npm was handed a download URL: %+v", body)
	}
}
