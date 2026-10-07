package cache

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/scan"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func hubMirrorArtifact(registryID, credentialID string) registry.Artifact {
	return registry.Artifact{
		Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest",
		UpstreamID: registryID, RegistryID: registryID, UpstreamCredentialID: credentialID,
	}
}

func newHubGateway(t *testing.T) (*Gateway, *upstreamHostQuotaAdapter, *memQuota) {
	t.Helper()
	adapter := &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      "registry-1.docker.io",
	}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	quota := newMemQuota()
	gw.Quota = quota
	return gw, adapter, quota
}

// Anonymous pulls draw on one budget per upstream and egress address, so an
// exhausted anonymous budget stops every tenant's anonymous mirrors, however
// many registries and tenants there are.
func TestQuotaKey_AnonymousMirrorsShareOneBudgetAcrossTenants(t *testing.T) {
	gw, adapter, quota := newHubGateway(t)
	quota.set("dockerhub-quota:anonymous:registry-1.docker.io", UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		_, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: tenant}, hubMirrorArtifact("reg-"+tenant, ""))
		var quotaErr *ErrUpstreamQuotaExhausted
		if !errors.As(err, &quotaErr) {
			t.Fatalf("%s: error = %v, want the shared anonymous budget to be exhausted", tenant, err)
		}
	}
	if adapter.calls != 0 {
		t.Fatalf("%d upstream calls with an exhausted anonymous budget", adapter.calls)
	}
}

// A mirror with a credential is metered per credential: the exhausted
// anonymous budget does not stop it, and neither does another credential's.
func TestQuotaKey_CredentialedMirrorHasItsOwnBudget(t *testing.T) {
	gw, adapter, quota := newHubGateway(t)
	quota.set("dockerhub-quota:anonymous:registry-1.docker.io", UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})
	quota.set("dockerhub-quota:credential:cred-other", UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	if _, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, hubMirrorArtifact("reg-1", "cred-1")); err != nil {
		t.Fatalf("credentialed fetch: %v, want it unaffected by other budgets", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("%d upstream calls, want 1", adapter.calls)
	}

	quota.set("dockerhub-quota:credential:cred-1", UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})
	art := hubMirrorArtifact("reg-1", "cred-1")
	art.Path = "manifests/other"
	_, _, err := gw.Fetch(context.Background(), auth.Principal{TenantID: "t1"}, art)
	var quotaErr *ErrUpstreamQuotaExhausted
	if !errors.As(err, &quotaErr) {
		t.Fatalf("error = %v, want the credential's own budget to be exhausted", err)
	}
}

// Two credentials for one upstream never wait on each other's rate limit,
// and the anonymous bucket is the upstream host's own.
func TestUpstreamRateKey_PerCredentialForMirrorRegistries(t *testing.T) {
	gw, adapter, _ := newHubGateway(t)
	if got := gw.upstreamRateKey(hubMirrorArtifact("r1", ""), adapter); got != "registry-1.docker.io" {
		t.Errorf("anonymous key = %q", got)
	}
	a, b := gw.upstreamRateKey(hubMirrorArtifact("r1", "c1"), adapter), gw.upstreamRateKey(hubMirrorArtifact("r2", "c2"), adapter)
	if a == b || a != "registry-1.docker.io#c1" {
		t.Errorf("credential keys = %q, %q, want one distinct bucket per credential", a, b)
	}
	legacy := registry.Artifact{Ecosystem: "docker", UpstreamID: "u1"}
	if got := gw.upstreamRateKey(legacy, adapter); got != "registry-1.docker.io" {
		t.Errorf("upstream row key = %q, want the host", got)
	}
}

// The fetch mode a caller passes wins over the tenant's settings: direct mode
// streams a layer without the scanning and policy gate, the default holds it.
func TestFetchWithAdapterMode_DirectSkipsTheGateAndCacheFirstKeepsIt(t *testing.T) {
	adapter := &fakeAdapter{name: "docker", body: "layer"}
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	gw.Scanner = fixedScanner{report: scan.Report{Findings: []scan.Finding{{Severity: scan.SeverityCritical}}}}
	gw.Policy = policy.SeverityThreshold{MaxSeverity: scan.SeverityMedium}
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:aa"}

	if _, _, err := gw.FetchWithAdapterMode(context.Background(), principal, art, adapter, FetchModeCacheFirst); err == nil {
		t.Fatal("cache-first mode served a layer the policy blocks")
	}
	rc, hit, err := gw.FetchWithAdapterMode(context.Background(), principal, art, adapter, FetchModeDirect)
	if err != nil || hit {
		t.Fatalf("direct mode: hit = %v, err = %v", hit, err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "layer" {
		t.Fatalf("body = %q", body)
	}
}

// metaLinkAdapter reports a Link header and then, optionally, an outage.
type metaLinkAdapter struct {
	fakeAdapter
	link string
	down bool
}

func (a *metaLinkAdapter) FetchMetadata(_ context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	if a.down {
		return registry.MetadataResult{}, &registry.ErrUpstreamStatus{StatusCode: http.StatusServiceUnavailable}
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(`{"tags":["a"]}`), ContentType: "application/json", Link: a.link}, nil
}

// A listing's Link header survives the metadata cache, including when the
// last good copy is served because the upstream is down.
func TestFetchMetadataLive_CarriesTheLinkHeaderThroughStaleServing(t *testing.T) {
	gw := staleGateway()
	adapter := &metaLinkAdapter{link: `</v2/library/alpine/tags/list?last=a>; rel="next"`}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "tags/list?n=1"}
	p := auth.Principal{TenantID: "t1"}

	res, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, adapter)
	if err != nil || res.Link != adapter.link || res.Stale {
		t.Fatalf("fresh: %+v, %v", res, err)
	}
	adapter.down = true
	res, err = gw.FetchMetadataLiveThrottled(context.Background(), p, art, adapter)
	if err != nil || !res.Stale || res.Link != adapter.link {
		t.Fatalf("stale: %+v, %v, want the cached copy with its Link", res, err)
	}
}

// A known-exhausted upstream quota is not spent on a listing the last good
// copy can answer; with no copy it is the quota error.
func TestFetchMetadataLiveThrottled_ExhaustedQuotaServesStaleOrFails(t *testing.T) {
	gw, _, quota := newHubGateway(t)
	adapter := &metaLinkAdapter{}
	art := hubMirrorArtifact("reg-1", "")
	art.Path = "tags/list"
	p := auth.Principal{TenantID: "t1"}

	if _, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, adapter); err != nil {
		t.Fatal(err)
	}
	quota.set("dockerhub-quota:anonymous:registry-1.docker.io", UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})
	// metaLinkAdapter has no UpstreamHost, so its quota key is the tenant's.
	quota.set(quotaKey("t1", "docker"), UpstreamQuotaSnapshot{Exhausted: true, ResetAt: time.Now().Add(time.Hour)})

	res, err := gw.FetchMetadataLiveThrottled(context.Background(), p, art, adapter)
	if err != nil || !res.Stale {
		t.Fatalf("exhausted with a copy: %+v, %v, want the stale copy", res, err)
	}
	other := art
	other.Path = "tags/list?n=5"
	_, err = gw.FetchMetadataLiveThrottled(context.Background(), p, other, adapter)
	var quotaErr *ErrUpstreamQuotaExhausted
	if !errors.As(err, &quotaErr) {
		t.Fatalf("exhausted without a copy: %v, want *ErrUpstreamQuotaExhausted", err)
	}
}
