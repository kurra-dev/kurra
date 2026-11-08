package rpmhosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fakeBlocklist blocks one package at one version.
type fakeBlocklist struct{ name, version string }

func (f fakeBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if v, ok := f.Blocked(art.Name, art.Version); ok {
		return v, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// HostedBlocks answers for the whole ecosystem, as the enterprise blocklist
// does.
func (f fakeBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return f, nil
}

func (f fakeBlocklist) Blocked(name, version string) (policy.Verdict, bool) {
	if name == f.name && version == f.version {
		return policy.Verdict{Decision: policy.Block}, true
	}
	return policy.Verdict{}, false
}

func (f fakeBlocklist) Fingerprint() string { return f.name + "@" + f.version }

// A package blocked after it was published is refused from then on and left
// out of the next snapshot's repodata, so dnf never selects it; the other
// packages stay listed and served. Unblocking lists it again.
func TestServe_ABlockedPackageIsRefusedAndLeftOutOfTheIndex(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	if p := e.primary(t, hostedSlug); !strings.Contains(p, "<name>kurra-test</name>") {
		t.Fatalf("primary before the block: %s", p)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "kurra-test", version: "1.0.0-1.noarch"}
	requireStatus(t, e.getMember("/rpm/"+hostedSlug+"/Packages/"+kurraTestFile), http.StatusUnavailableForLegalReasons)
	e.requireServed(t, hostedSlug, supFile)
	if p := e.primary(t, hostedSlug); strings.Contains(p, "<name>kurra-test</name>") || !strings.Contains(p, "<name>vfy-sup</name>") {
		t.Fatalf("primary after the block: %s", p)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "nothing"}
	if p := e.primary(t, hostedSlug); !strings.Contains(p, "<name>kurra-test</name>") {
		t.Fatalf("primary after unblocking: %s", p)
	}
	e.requireServed(t, hostedSlug, kurraTestFile)
}
