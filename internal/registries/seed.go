package registries

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// SeedMirror is one default mirror every tenant gets: an ordinary mirror
// registry of an ecosystem's public upstream. Key identifies the default
// for good, so a seed that was removed is never created again.
type SeedMirror struct {
	Key         string
	Ecosystem   ecosystem.Ecosystem
	DisplayName string
	UpstreamURL string
	// Slug is the fixed slug of a path-addressed default. Empty for a
	// hostname-addressed one, whose slug is SlugPrefix plus a random
	// suffix: those slugs are unique across all tenants.
	Slug       string
	SlugPrefix string
}

// SeedMirrors is the default set. Upstream URLs are the ones each
// ecosystem adapter uses for the public registry. There is no default for
// apt, rpm or helm: they have no single public upstream.
var SeedMirrors = []SeedMirror{
	{Key: "npmjs", Ecosystem: ecosystem.NPM, DisplayName: "npm", Slug: "npmjs", UpstreamURL: "https://registry.npmjs.org"},
	{Key: "pypi", Ecosystem: ecosystem.PyPI, DisplayName: "PyPI", Slug: "pypi", UpstreamURL: "https://pypi.org"},
	{Key: "maven-central", Ecosystem: ecosystem.Maven, DisplayName: "Maven Central", Slug: "maven-central", UpstreamURL: "https://repo1.maven.org/maven2"},
	{Key: "nuget-org", Ecosystem: ecosystem.NuGet, DisplayName: "NuGet Gallery", Slug: "nuget-org", UpstreamURL: "https://api.nuget.org/v3/index.json"},
	{Key: "go-proxy", Ecosystem: ecosystem.Go, DisplayName: "Go module proxy", Slug: "go-proxy", UpstreamURL: "https://proxy.golang.org"},
	{Key: "crates-io", Ecosystem: ecosystem.Cargo, DisplayName: "crates.io", Slug: "crates-io", UpstreamURL: "https://index.crates.io"},
	{Key: "rubygems", Ecosystem: ecosystem.RubyGems, DisplayName: "RubyGems", Slug: "rubygems", UpstreamURL: "https://rubygems.org"},
	{Key: "packagist", Ecosystem: ecosystem.Composer, DisplayName: "Packagist", Slug: "packagist", UpstreamURL: "https://repo.packagist.org"},
	{Key: "docker-hub", Ecosystem: ecosystem.Docker, DisplayName: "Docker Hub", SlugPrefix: "docker-hub", UpstreamURL: "https://registry-1.docker.io"},
	{Key: "terraform-registry", Ecosystem: ecosystem.Terraform, DisplayName: "Terraform Registry", SlugPrefix: "terraform", UpstreamURL: "https://registry.terraform.io"},
}

// seedSuffixAttempts bounds the retries when a generated slug collides.
const seedSuffixAttempts = 8

// SeedStore is what EnsureSeedMirrors needs from a Store.
type SeedStore interface {
	Create(ctx context.Context, r Registry) (Registry, error)
	ListSeedKeys(ctx context.Context, tenantID string) ([]string, error)
}

// SeedResult reports what one EnsureSeedMirrors run did.
type SeedResult struct {
	Created []Registry
	// SkippedBaseDomain counts hostname-addressed defaults not created
	// because no registry base domain is configured; a later run creates
	// them once it is.
	SkippedBaseDomain int
	// Conflicts lists defaults left out because their slug is held by a
	// registry that is not that seed.
	Conflicts []string
}

// SeedOption changes which defaults EnsureSeedMirrors creates.
type SeedOption func(*seedOptions)

type seedOptions struct {
	skipAnonymousDockerHub bool
}

// SkipAnonymousDockerHub leaves out, when skip is set, the default Docker Hub
// mirror, which has no credential: for an edition that requires a Docker Hub
// mirror to have one. Nothing is recorded for it, so a later run without the
// option creates it.
func SkipAnonymousDockerHub(skip bool) SeedOption {
	return func(o *seedOptions) { o.skipAnonymousDockerHub = skip }
}

// EnsureSeedMirrors gives the tenant any default mirror it does not have a
// row for yet. It is idempotent: a default that exists in any state,
// including removed, is left alone, and registries that are not defaults
// are never touched. A default that fails to create does not stop the
// others; the returned error joins the failures. A default an option leaves
// out is not created and leaves no row, so a later run without the option
// creates it.
func EnsureSeedMirrors(ctx context.Context, store SeedStore, tenantID string, opts ...SeedOption) (SeedResult, error) {
	var o seedOptions
	for _, opt := range opts {
		opt(&o)
	}
	var res SeedResult
	have, err := seedKeySet(ctx, store, tenantID)
	if err != nil {
		return res, err
	}
	var errs []error
	for _, seed := range SeedMirrors {
		if have[seed.Key] {
			continue
		}
		if o.skipAnonymousDockerHub && (Registry{Ecosystem: seed.Ecosystem, Kind: KindMirror, UpstreamURL: seed.UpstreamURL}).AnonymousDockerHub() {
			continue
		}
		r, outcome, err := createSeed(ctx, store, tenantID, seed)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("seed %s: %w", seed.Key, err))
		case outcome == seedCreated:
			res.Created = append(res.Created, r)
		case outcome == seedNoBaseDomain:
			res.SkippedBaseDomain++
		case outcome == seedConflict:
			res.Conflicts = append(res.Conflicts, seed.Key)
		}
	}
	return res, errors.Join(errs...)
}

func seedKeySet(ctx context.Context, store SeedStore, tenantID string) (map[string]bool, error) {
	keys, err := store.ListSeedKeys(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	have := make(map[string]bool, len(keys))
	for _, k := range keys {
		have[k] = true
	}
	return have, nil
}

type seedOutcome int

const (
	seedCreated seedOutcome = iota
	seedNoBaseDomain
	seedConflict
	// seedExists means a concurrent run created the default first.
	seedExists
)

func createSeed(ctx context.Context, store SeedStore, tenantID string, seed SeedMirror) (Registry, seedOutcome, error) {
	attempts := 1
	if seed.Slug == "" {
		attempts = seedSuffixAttempts
	}
	for range attempts {
		slug := seed.Slug
		if slug == "" {
			slug = seed.SlugPrefix + "-" + randomSuffix()
		}
		r, err := store.Create(ctx, Registry{
			TenantID: tenantID, Ecosystem: seed.Ecosystem, Kind: KindMirror,
			Slug: slug, DisplayName: seed.DisplayName, UpstreamURL: seed.UpstreamURL,
			SeedKey: seed.Key,
		})
		switch {
		case err == nil:
			return r, seedCreated, nil
		case errors.Is(err, ErrBaseDomainNotConfigured):
			return Registry{}, seedNoBaseDomain, nil
		case errors.Is(err, ErrConflict):
			// Either a concurrent run created this default, or the slug is
			// taken by another registry; only a generated slug is worth
			// retrying.
			have, kerr := seedKeySet(ctx, store, tenantID)
			if kerr != nil {
				return Registry{}, 0, kerr
			}
			if have[seed.Key] {
				return Registry{}, seedExists, nil
			}
			continue
		default:
			return Registry{}, 0, err
		}
	}
	slog.WarnContext(ctx, "default mirror skipped: slug already in use", "tenant_id", tenantID, "seed", seed.Key)
	return Registry{}, seedConflict, nil
}

// randomSuffix is six random characters of a-z and 0-9. A variable so
// tests can force collisions.
var randomSuffix = func() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// SeedBackfillStore lists the tenants a backfill visits, in id order.
type SeedBackfillStore interface {
	SeedStore
	ListSeedCandidateTenants(ctx context.Context, afterID string, limit int) ([]string, error)
}

// BackfillSeedMirrors runs EnsureSeedMirrors for every live tenant, a page
// at a time. A tenant that fails is logged and skipped; the run goes on.
// It returns how many registries it created and how many tenants failed.
// opts apply to every tenant as to EnsureSeedMirrors.
func BackfillSeedMirrors(ctx context.Context, store SeedBackfillStore, opts ...SeedOption) (created, failed int, err error) {
	const pageSize = 100
	after := ""
	for {
		ids, err := store.ListSeedCandidateTenants(ctx, after, pageSize)
		if err != nil {
			return created, failed, err
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return created, failed, ctx.Err()
			}
			res, err := EnsureSeedMirrors(ctx, store, id, opts...)
			created += len(res.Created)
			if err != nil {
				failed++
				slog.ErrorContext(ctx, "seed default mirrors for tenant", "tenant_id", id, "error", err)
			}
		}
		if len(ids) < pageSize {
			return created, failed, nil
		}
		after = ids[len(ids)-1]
	}
}
