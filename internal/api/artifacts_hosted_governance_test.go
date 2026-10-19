package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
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

// The hosted RPM *package* serve does not set OwnBlocklistPolicy (only its
// metadata serve does), so the wire blocks a denied RPM package — the console
// must too. apt and apk flag on their package serves, so those stay skipped.
// Regression guard for the 2026-10-19c security audit Finding 6.
func TestHostedFileRefused_RPMPackageIsBlockedButAptApkFlag(t *testing.T) {
	gw := cache.New(registry.NewManager(), storagetest.Shared{Store: storagetest.NewPresignStore()})
	gw.Blocklist = ecosystemBlocklist{ecosystem: registries.RPM}
	deps := Deps{Gateway: gw}
	principal := auth.Principal{TenantID: "t1"}

	rpmRec := catalog.Record{Ecosystem: "rpm-published", Name: "nginx", Version: "1.0.0", Path: "nginx-1.0.0.rpm"}
	if _, refused := hostedFileRefused(context.Background(), deps, principal, rpmRec); !refused {
		t.Fatal("a denied hosted rpm package was skipped by the console blocklist; it must be refused like the wire")
	}

	gw.Blocklist = ecosystemBlocklist{ecosystem: registries.Apt}
	aptRec := catalog.Record{Ecosystem: "apt-published", Name: "nginx", Version: "1.0.0", Path: "pool/nginx.deb"}
	if _, refused := hostedFileRefused(context.Background(), deps, principal, aptRec); refused {
		t.Fatal("an apt hosted serve flags rather than blocks; the console must not refuse it")
	}
}
