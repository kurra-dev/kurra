package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// ecosystemBlocklist blocks every artifact of one ecosystem, as a governance
// override or advisory block on a hosted package does on the wire, where the
// registry's own ecosystem is checked.
type ecosystemBlocklist struct{ ecosystem ecosystem.Ecosystem }

func (b ecosystemBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if art.Ecosystem == string(b.ecosystem) {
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

// The console's download check names the file as hosted, so a check that looks
// a package up in a public source can leave it alone.
func TestHostedFileRefused_MarksTheArtifactHosted(t *testing.T) {
	rec := catalog.Record{Ecosystem: "npm-published", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	gw := cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()})
	checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
	gw.Blocklist = checker
	hostedFileRefused(context.Background(), Deps{Gateway: gw}, auth.Principal{TenantID: "t1"}, rec)
	if len(checker.arts) != 1 || !checker.arts[0].Hosted || checker.arts[0].Ecosystem != "npm" {
		t.Fatalf("blocklist asked about %+v, want the npm artifact marked hosted", checker.arts)
	}
}

// A blocklist that cannot answer withholds the console download of a hosted
// file for a tenant that refuses in that case, and not for one that does not.
func TestHostedFileRefused_UnavailableBlocklist(t *testing.T) {
	rec := catalog.Record{Ecosystem: "npm-published", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
	principal := auth.Principal{TenantID: "t1"}
	build := func(settings map[string]any) Deps {
		gw := cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()})
		gw.Blocklist = &fakeBlocklistChecker{err: errors.New("governance store down")}
		gw.Settings = fakeSettingsResolver{settings: settings}
		return Deps{Gateway: gw}
	}

	reason, refused := hostedFileRefused(context.Background(), build(map[string]any{cache.GovernanceFailClosedKey: true}), principal, rec)
	if !refused || !strings.Contains(reason, "could not check policy") {
		t.Fatalf("fail-closed tenant: refused = %v, reason = %q; want not_available with the unavailable message", refused, reason)
	}
	if _, refused := hostedFileRefused(context.Background(), build(map[string]any{}), principal, rec); refused {
		t.Fatal("a tenant that did not ask to refuse was refused")
	}

	// apt keeps its own policy: flagged, never refused here.
	aptRec := catalog.Record{Ecosystem: "apt-published", Name: "nginx", Version: "1.0.0", Path: "pool/nginx.deb"}
	if _, refused := hostedFileRefused(context.Background(), build(map[string]any{cache.GovernanceFailClosedKey: true}), principal, aptRec); refused {
		t.Fatal("an apt hosted serve flags rather than blocks; the console must not refuse it")
	}
}

// A mirror row's presign that the gateway could not check is a not_available
// reason, not an internal error.
func TestGovernanceRefusal_Unavailable(t *testing.T) {
	err := fmt.Errorf("presign: %w", &cache.ErrBlocklistUnavailable{Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"}})
	reason, refused := governanceRefusal(err)
	if !refused || !strings.Contains(reason, "could not check policy") {
		t.Fatalf("refused = %v, reason = %q; want the unavailable message", refused, reason)
	}
}

// The hosted RPM *package* serve does not set OwnBlocklistPolicy (only its
// metadata serve does), so the wire blocks a denied RPM package — the console
// must too. apt and apk flag on their package serves, so those stay skipped.
// Regression guard for the 2026-10-19c security audit Finding 6.
func TestHostedFileRefused_RPMPackageIsBlockedButAptApkFlag(t *testing.T) {
	gw := cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()})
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
