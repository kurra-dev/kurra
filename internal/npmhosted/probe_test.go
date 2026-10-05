package npmhosted_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

func authPrincipal(tenantID string) auth.Principal { return auth.Principal{TenantID: tenantID} }

type credByID map[string]string

func (c credByID) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	secret, ok := c[id]
	if !ok {
		return upstreamcred.Resolved{}, errors.New("credential not found")
	}
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, Scheme: "bearer"}, Secret: secret}, nil
}

func newProber(t *testing.T) (*npmhosted.Prober, *fakeRegistries, *cache.Gateway) {
	t.Helper()
	reg := registry.NewManager()
	reg.Register(npm.New())
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.UpstreamCredentials = credByID{"cred-a": "token-a", "cred-b": "token-b"}
	regs := &fakeRegistries{}
	return &npmhosted.Prober{Registries: regs, Gateway: gw, Client: http.DefaultClient, Timeout: time.Second}, regs, gw
}

func mirrorRow(tenant, slug, upstream, cred string) registries.Registry {
	return registries.Registry{TenantID: tenant, Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: slug, DisplayName: slug, UpstreamURL: upstream, UpstreamCredentialID: cred}
}

func TestProber_AsksEveryMirrorUpstreamWithItsCredential(t *testing.T) {
	prober, regs, _ := newProber(t)
	a, b, c := newFakeNpmUpstream(t), newFakeNpmUpstream(t), newFakeNpmUpstream(t)
	b.setPublic("left-pad")
	regs.add(mirrorRow("t1", "a", a.URL, "cred-a"))
	regs.add(mirrorRow("t1", "b", b.URL+"/", "cred-b"))
	// Another tenant's mirror and a hosted registry are not asked.
	regs.add(mirrorRow("t2", "c", c.URL, ""))
	regs.add(registries.Registry{TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "h", DisplayName: "h"})

	res, err := prober.Probe(t.Context(), "org-1", "t1", registries.NPM, "left-pad")
	if err != nil || res.Outcome != reservations.ProbePublic || res.FromCache || len(res.Found) != 1 || res.Found[0].Slug != "b" || len(res.Failed) != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if h := a.requests(); len(h) != 1 || h[0].Authorization != "Bearer token-a" || h[0].Path != "/left-pad" {
		t.Fatalf("upstream a requests = %+v", h)
	}
	if h := b.requests(); len(h) != 1 || h[0].Authorization != "Bearer token-b" {
		t.Fatalf("upstream b requests = %+v", h)
	}
	if len(c.requests()) != 0 {
		t.Fatal("another tenant's upstream was probed")
	}

	// Nobody has it.
	res, err = prober.Probe(t.Context(), "org-1", "t1", registries.NPM, "unknown")
	if err != nil || res.Outcome != reservations.ProbeNotPublic || len(res.Found) != 0 {
		t.Fatalf("not public: %+v, %v", res, err)
	}
	// A tenant with no mirrors has nothing to ask.
	res, err = prober.Probe(t.Context(), "org-1", "t3", registries.NPM, "left-pad")
	if err != nil || res.Outcome != reservations.ProbeNotPublic {
		t.Fatalf("no mirrors: %+v, %v", res, err)
	}
}

// Mirrors sharing an upstream and a credential are asked once; a different
// credential is a different view of the registry and is asked as well.
func TestProber_DeduplicatesByUpstreamAndCredential(t *testing.T) {
	prober, regs, _ := newProber(t)
	up := newFakeNpmUpstream(t)
	up.setPublic("shared")
	regs.add(mirrorRow("t1", "one", up.URL, "cred-a"))
	regs.add(mirrorRow("t1", "two", up.URL, "cred-a"))
	regs.add(mirrorRow("t1", "three", up.URL, "cred-b"))

	res, err := prober.Probe(t.Context(), "", "t1", registries.NPM, "shared")
	if err != nil || res.Outcome != reservations.ProbePublic {
		t.Fatalf("%+v, %v", res, err)
	}
	if n := len(up.requests()); n != 2 {
		t.Fatalf("upstream requests = %d, want 2 (cred-a once, cred-b once)", n)
	}
	// Every mirror of a group that found the name is named.
	if len(res.Found) != 3 {
		t.Fatalf("found = %+v, want all three mirrors", res.Found)
	}
}

// An upstream that cannot answer is "failed"; its mirror's own cache records
// are consulted, and another upstream's answer still counts.
func TestProber_FailedUpstreamsUseCacheRecords(t *testing.T) {
	prober, regs, gw := newProber(t)
	broken, healthy := newFakeNpmUpstream(t), newFakeNpmUpstream(t)
	broken.setStatus("pkg", http.StatusInternalServerError)
	m1 := regs.add(mirrorRow("t1", "broken", broken.URL, ""))
	regs.add(mirrorRow("t1", "healthy", healthy.URL, ""))
	principal := authPrincipal("t1")

	// Failed and no record: unavailable, listing the failed mirror.
	res, err := prober.Probe(t.Context(), "", "t1", registries.NPM, "pkg")
	if err != nil || res.Outcome != reservations.ProbeUnavailable || len(res.Failed) != 1 || res.Failed[0].ID != m1.ID || len(res.Found) != 0 {
		t.Fatalf("no record: %+v, %v", res, err)
	}

	// An in-memory packument record of the failed mirror.
	art := registry.Artifact{Ecosystem: registries.NPM, Name: "pkg", RegistryID: m1.ID}
	broken.setStatus("pkg", 0)
	broken.setPublic("pkg")
	adapter := npm.NewForUpstream(broken.URL, nil)
	if _, _, _, err := gw.FetchMetadataLive(t.Context(), principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	broken.setStatus("pkg", http.StatusBadGateway)
	res, err = prober.Probe(t.Context(), "", "t1", registries.NPM, "pkg")
	if err != nil || res.Outcome != reservations.ProbePublic || !res.FromCache || len(res.Found) != 1 || res.Found[0].ID != m1.ID || len(res.Failed) != 1 {
		t.Fatalf("with a cached packument: %+v, %v", res, err)
	}

	// A catalog record (a cached tarball) counts too.
	prober.Cache = &fakePrefixCache{keys: []string{registries.StoragePrefix(m1.ID) + "npm/other/other-1.0.0.tgz"}}
	broken.setStatus("other", http.StatusInternalServerError)
	res, err = prober.Probe(t.Context(), "", "t1", registries.NPM, "other")
	if err != nil || res.Outcome != reservations.ProbePublic || !res.FromCache {
		t.Fatalf("with a cached tarball: %+v, %v", res, err)
	}

	// A healthy upstream that has the name wins over a failed one: not from
	// the cache.
	healthy.setPublic("both")
	broken.setStatus("both", http.StatusInternalServerError)
	res, err = prober.Probe(t.Context(), "", "t1", registries.NPM, "both")
	if err != nil || res.Outcome != reservations.ProbePublic || res.FromCache || len(res.Found) != 1 || res.Found[0].Slug != "healthy" {
		t.Fatalf("one healthy upstream with the name: %+v, %v", res, err)
	}
}

// A mirror whose credential cannot be resolved is not contacted at all and
// counts as failed.
func TestProber_UnresolvableCredentialFailsClosed(t *testing.T) {
	prober, regs, _ := newProber(t)
	up := newFakeNpmUpstream(t)
	up.setPublic("pkg")
	regs.add(mirrorRow("t1", "m", up.URL, "cred-gone"))

	res, err := prober.Probe(t.Context(), "", "t1", registries.NPM, "pkg")
	if err != nil || res.Outcome != reservations.ProbeUnavailable || len(res.Failed) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if len(up.requests()) != 0 {
		t.Fatal("the upstream was contacted without its credential")
	}
}
