package registries

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// seedFake is a minimal SeedStore with the real store's conflict rules:
// path slugs are unique per tenant and ecosystem, hostname slugs globally,
// and seed keys per tenant.
type seedFake struct {
	rows       []Registry
	baseDomain bool
	creates    int
}

func (f *seedFake) Create(_ context.Context, r Registry) (Registry, error) {
	f.creates++
	addressing, _ := AddressingFor(r.Ecosystem, r.Settings)
	if addressing == AddressingHostname && !f.baseDomain {
		return Registry{}, ErrBaseDomainNotConfigured
	}
	if err := ValidateSlugFor(addressing, r.Slug); err != nil {
		return Registry{}, err
	}
	for _, o := range f.rows {
		sameSeed := r.SeedKey != "" && o.TenantID == r.TenantID && o.SeedKey == r.SeedKey
		sameSlug := o.Slug == r.Slug && (addressing == AddressingHostname && o.Addressing == addressing ||
			o.TenantID == r.TenantID && o.Ecosystem == r.Ecosystem)
		if sameSeed || sameSlug {
			return Registry{}, ErrConflict
		}
	}
	r.ID = strconv.Itoa(len(f.rows) + 1)
	r.Addressing = addressing
	r.State = StateActive
	f.rows = append(f.rows, r)
	return r, nil
}

func (f *seedFake) ListSeedKeys(_ context.Context, tenantID string) ([]string, error) {
	var keys []string
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.SeedKey != "" {
			keys = append(keys, r.SeedKey)
		}
	}
	return keys, nil
}

func (f *seedFake) forTenant(tenantID string) (n int) {
	for _, r := range f.rows {
		if r.TenantID == tenantID {
			n++
		}
	}
	return n
}

func TestSeedMirrorTableIsValid(t *testing.T) {
	keys := map[string]bool{}
	fixed := map[string]bool{}
	for _, s := range SeedMirrors {
		if keys[s.Key] {
			t.Errorf("duplicate seed key %q", s.Key)
		}
		keys[s.Key] = true

		addressing, ok := AddressingFor(s.Ecosystem, nil)
		if !ok {
			t.Errorf("%s: unknown ecosystem %q", s.Key, s.Ecosystem)
			continue
		}
		if u, err := url.Parse(s.UpstreamURL); err != nil || u.Scheme != "https" || u.Host == "" {
			t.Errorf("%s: bad upstream url %q", s.Key, s.UpstreamURL)
		}
		switch addressing {
		case AddressingPath:
			if s.Slug == "" || s.SlugPrefix != "" {
				t.Errorf("%s: a path-addressed default needs a fixed slug", s.Key)
			}
			if err := ValidateSlug(s.Slug); err != nil {
				t.Errorf("%s: %v", s.Key, err)
			}
			if k := string(s.Ecosystem) + "/" + s.Slug; fixed[k] {
				t.Errorf("duplicate fixed slug %s", k)
			} else {
				fixed[k] = true
			}
		case AddressingHostname:
			if s.Slug != "" || s.SlugPrefix == "" {
				t.Errorf("%s: a hostname-addressed default needs a generated slug", s.Key)
			}
			if err := ValidateHostnameSlug(s.SlugPrefix + "-" + randomSuffix()); err != nil {
				t.Errorf("%s: %v", s.Key, err)
			}
		}
		if s.Ecosystem == ecosystem.Apt || s.Ecosystem == ecosystem.RPM || s.Ecosystem == ecosystem.Apk || s.Ecosystem == ecosystem.Helm {
			t.Errorf("%s: %s has no default", s.Key, s.Ecosystem)
		}
	}
}

func TestEnsureSeedMirrorsCreatesTheSetOnce(t *testing.T) {
	f := &seedFake{baseDomain: true}
	ctx := context.Background()

	res, err := EnsureSeedMirrors(ctx, f, "t1")
	if err != nil || len(res.Created) != len(SeedMirrors) {
		t.Fatalf("first run: created %d, err %v; want %d", len(res.Created), err, len(SeedMirrors))
	}
	for _, r := range res.Created {
		if r.Kind != KindMirror || r.SeedKey == "" || r.State != StateActive {
			t.Errorf("unexpected seeded row %+v", r)
		}
	}

	before := f.creates
	res, err = EnsureSeedMirrors(ctx, f, "t1")
	if err != nil || len(res.Created) != 0 || f.creates != before {
		t.Fatalf("second run created %d rows with %d create calls, err %v; want none", len(res.Created), f.creates-before, err)
	}
}

// An edition that requires a Docker Hub credential leaves the anonymous
// Docker Hub default out and records nothing for it, so a run without the
// option still creates it.
func TestEnsureSeedMirrorsCanSkipTheAnonymousDockerHubMirror(t *testing.T) {
	f := &seedFake{baseDomain: true}
	ctx := context.Background()

	res, err := EnsureSeedMirrors(ctx, f, "t1", SkipAnonymousDockerHub(true))
	if err != nil || len(res.Created) != len(SeedMirrors)-1 {
		t.Fatalf("skipping: created %d, err %v; want all but one", len(res.Created), err)
	}
	for _, r := range f.rows {
		if r.SeedKey == "docker-hub" {
			t.Fatalf("the Docker Hub default was seeded: %+v", r)
		}
	}

	res, err = EnsureSeedMirrors(ctx, f, "t1", SkipAnonymousDockerHub(false))
	if err != nil || len(res.Created) != 1 || res.Created[0].SeedKey != "docker-hub" {
		t.Fatalf("a later run without skipping created %+v, err %v; want the Docker Hub default", res.Created, err)
	}
}

func TestEnsureSeedMirrorsDoesNotRecreateRemovedSeed(t *testing.T) {
	f := &seedFake{baseDomain: true}
	ctx := context.Background()
	if _, err := EnsureSeedMirrors(ctx, f, "t1"); err != nil {
		t.Fatal(err)
	}
	for i := range f.rows {
		if f.rows[i].SeedKey == "npmjs" {
			f.rows[i].State = StateRemoved
		}
	}
	n := len(f.rows)
	if _, err := EnsureSeedMirrors(ctx, f, "t1"); err != nil {
		t.Fatal(err)
	}
	if len(f.rows) != n {
		t.Fatalf("rows went from %d to %d; a removed default must stay removed", n, len(f.rows))
	}
}

func TestEnsureSeedMirrorsWithoutBaseDomain(t *testing.T) {
	f := &seedFake{}
	ctx := context.Background()
	res, err := EnsureSeedMirrors(ctx, f, "t1")
	if err != nil {
		t.Fatal(err)
	}
	hostnameSeeds := 0
	for _, s := range SeedMirrors {
		if s.Slug == "" {
			hostnameSeeds++
		}
	}
	if res.SkippedBaseDomain != hostnameSeeds || len(res.Created) != len(SeedMirrors)-hostnameSeeds {
		t.Fatalf("created %d, skipped %d; want %d and %d", len(res.Created), res.SkippedBaseDomain, len(SeedMirrors)-hostnameSeeds, hostnameSeeds)
	}

	f.baseDomain = true
	res, err = EnsureSeedMirrors(ctx, f, "t1")
	if err != nil || len(res.Created) != hostnameSeeds {
		t.Fatalf("after configuring the base domain: created %d, err %v; want %d", len(res.Created), err, hostnameSeeds)
	}
	if f.forTenant("t1") != len(SeedMirrors) {
		t.Fatalf("tenant has %d rows, want %d", f.forTenant("t1"), len(SeedMirrors))
	}
}

func TestEnsureSeedMirrorsRetriesGeneratedSlugConflict(t *testing.T) {
	f := &seedFake{baseDomain: true}
	// Another tenant already holds docker-hub-aaaaaa.
	f.rows = append(f.rows, Registry{TenantID: "other", Ecosystem: ecosystem.Docker, Slug: "docker-hub-aaaaaa", Addressing: AddressingHostname})

	suffixes := []string{"aaaaaa", "aaaaaa", "bbbbbb"}
	orig := randomSuffix
	t.Cleanup(func() { randomSuffix = orig })
	randomSuffix = func() string {
		if len(suffixes) == 0 {
			return orig()
		}
		s := suffixes[0]
		suffixes = suffixes[1:]
		return s
	}

	res, err := EnsureSeedMirrors(context.Background(), f, "t1")
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, r := range res.Created {
		if r.SeedKey == "docker-hub" {
			got = r.Slug
		}
	}
	if got == "" || got == "docker-hub-aaaaaa" {
		t.Fatalf("docker default slug = %q, want a retried free slug", got)
	}
	if len(res.Created) != len(SeedMirrors) {
		t.Fatalf("created %d, want %d", len(res.Created), len(SeedMirrors))
	}
}

func TestEnsureSeedMirrorsLeavesOtherRowsAlone(t *testing.T) {
	f := &seedFake{baseDomain: true}
	// An admin already made their own npmjs mirror: it holds the fixed slug.
	own := Registry{TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: KindMirror, Slug: "npmjs", DisplayName: "Mine", UpstreamURL: "https://example.com"}
	if _, err := f.Create(context.Background(), own); err != nil {
		t.Fatal(err)
	}
	res, err := EnsureSeedMirrors(context.Background(), f, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0] != "npmjs" {
		t.Fatalf("conflicts = %v, want [npmjs]", res.Conflicts)
	}
	if f.rows[0].DisplayName != "Mine" || f.rows[0].SeedKey != "" {
		t.Fatalf("admin row was modified: %+v", f.rows[0])
	}
}

func TestEnsureSeedMirrorsIsTenantScoped(t *testing.T) {
	f := &seedFake{baseDomain: true}
	ctx := context.Background()
	if _, err := EnsureSeedMirrors(ctx, f, "t1"); err != nil {
		t.Fatal(err)
	}
	res, err := EnsureSeedMirrors(ctx, f, "t2")
	if err != nil || len(res.Created) != len(SeedMirrors) {
		t.Fatalf("t2: created %d, err %v; want %d", len(res.Created), err, len(SeedMirrors))
	}
	if f.forTenant("t1") != len(SeedMirrors) || f.forTenant("t2") != len(SeedMirrors) {
		t.Fatalf("t1 has %d rows, t2 has %d", f.forTenant("t1"), f.forTenant("t2"))
	}
}

func TestEnsureSeedMirrorsReportsOtherErrors(t *testing.T) {
	boom := errors.New("boom")
	res, err := EnsureSeedMirrors(context.Background(), failingSeedStore{boom}, "t1")
	if !errors.Is(err, boom) || len(res.Created) != 0 {
		t.Fatalf("got %v, %d created; want boom", err, len(res.Created))
	}
}

type failingSeedStore struct{ err error }

func (f failingSeedStore) Create(context.Context, Registry) (Registry, error) {
	return Registry{}, f.err
}
func (f failingSeedStore) ListSeedKeys(context.Context, string) ([]string, error) { return nil, nil }
