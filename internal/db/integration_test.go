package db_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	bucketpg "github.com/kurra-dev/kurra/internal/bucket/postgres"
	"github.com/kurra-dev/kurra/internal/catalog"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/githubauth"
	githubauthpg "github.com/kurra-dev/kurra/internal/githubauth/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/session"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	usagepg "github.com/kurra-dev/kurra/internal/usage/postgres"
)

// TestPlatformIntegration exercises the migrated schema plus the
// tenancy/auth/usage stores together against a real PostgreSQL database.
// Skipped unless KURRA_TEST_DATABASE_URL is set — `make dev-deps` runs a
// local instance to point it at.
func TestPlatformIntegration(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()

	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	orgStore := orgpg.New(database)
	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)
	usageStore := usagepg.New(database)
	registryStore := registriespg.New(database, "integration.test")
	bucketStore := bucketpg.New(database)
	sessionStore := sessionpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	user, err := tenancyStore.CreateUser(ctx, organization.ID, "owner@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	if m, err := tenancyStore.GetMembership(ctx, user.ID, tenant.ID); err != nil || m.Role != tenancy.RoleAdmin {
		t.Fatalf("GetMembership: %v, %+v", err, m)
	}

	token, err := tokenStore.CreateToken(ctx, tenant.ID, "ci", tenancy.RoleAdmin, user.ID)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if token.Plaintext == "" {
		t.Fatal("expected a plaintext token")
	}

	principal, err := tokenStore.VerifyToken(ctx, token.Plaintext)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if principal.TenantID != tenant.ID || principal.Role != tenancy.RoleAdmin {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	if principal.OrganizationID != organization.ID {
		t.Fatalf("expected VerifyToken to resolve OrganizationID via the tenants join, got %q, want %q", principal.OrganizationID, organization.ID)
	}

	if err := tokenStore.RevokeToken(ctx, tenant.ID, token.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := tokenStore.VerifyToken(ctx, token.Plaintext); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken after revoke, got %v", err)
	}

	if err := usageStore.RecordRequest(ctx, tenant.ID, "npm", 1024, false); err != nil {
		t.Fatalf("RecordRequest (miss): %v", err)
	}
	if err := usageStore.RecordRequest(ctx, tenant.ID, "npm", 512, true); err != nil {
		t.Fatalf("RecordRequest (hit): %v", err)
	}

	counters, err := usageStore.TenantUsage(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	if len(counters) != 1 {
		t.Fatalf("expected 1 ecosystem's counters, got %d: %+v", len(counters), counters)
	}
	c := counters[0]
	if c.Ecosystem != "npm" || c.RequestCount != 2 || c.CacheHitCount != 1 || c.BytesServed != 1536 {
		t.Fatalf("unexpected counters: %+v", c)
	}

	// The artifact catalog (search/inspect) round-trips through the
	// store: a first RecordCache inserts with download_count 1, a second
	// against the same storage key (simulating a re-populate after
	// eviction) refreshes the checksums/size and increments
	// download_count rather than treating it as a distinct artifact —
	// and leaves cached_at (first-seen) alone. RecordAccess then models
	// an ordinary cache hit.
	catalogStore := catalogpg.New(database)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0"}
	storageKey := tenant.ID + "/" + art.CacheKey()

	if err := catalogStore.RecordCache(ctx, tenant.ID, storageKey, art, 1024, "sha256hex", "sha1hex", "sha512-sri"); err != nil {
		t.Fatalf("RecordCache: %v", err)
	}
	rec, err := catalogStore.Get(ctx, tenant.ID, art.Ecosystem, art.Name, art.Version, art.Path)
	if err != nil {
		t.Fatalf("catalog Get: %v", err)
	}
	if rec.SizeBytes != 1024 || rec.SHA256 != "sha256hex" || rec.DownloadCount != 1 {
		t.Fatalf("unexpected catalog record after first RecordCache: %+v", rec)
	}
	firstCachedAt := rec.CachedAt

	if err := catalogStore.RecordCache(ctx, tenant.ID, storageKey, art, 2048, "sha256hex-v2", "sha1hex-v2", "sha512-sri-v2"); err != nil {
		t.Fatalf("RecordCache (re-populate): %v", err)
	}
	rec, err = catalogStore.Get(ctx, tenant.ID, art.Ecosystem, art.Name, art.Version, art.Path)
	if err != nil {
		t.Fatalf("catalog Get (after re-populate): %v", err)
	}
	if rec.SizeBytes != 2048 || rec.SHA256 != "sha256hex-v2" || rec.DownloadCount != 2 {
		t.Fatalf("expected refreshed size/hash and incremented download_count, got %+v", rec)
	}
	if !rec.CachedAt.Equal(firstCachedAt) {
		t.Fatalf("expected cached_at to stay at its first-seen value, got %v, want %v", rec.CachedAt, firstCachedAt)
	}

	if err := catalogStore.RecordAccess(ctx, storageKey); err != nil {
		t.Fatalf("RecordAccess: %v", err)
	}
	rec, err = catalogStore.Get(ctx, tenant.ID, art.Ecosystem, art.Name, art.Version, art.Path)
	if err != nil {
		t.Fatalf("catalog Get (after access): %v", err)
	}
	if rec.DownloadCount != 3 {
		t.Fatalf("expected download_count 3 after RecordAccess, got %d", rec.DownloadCount)
	}

	if _, err := catalogStore.Get(ctx, tenant.ID, "npm", "left-pad", "9.9.9", ""); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for an unknown version, got %v", err)
	}

	// List keyset-paginates by (name, id) — a page-size-1 query over two
	// distinct names should report has_more and hand back a cursor that
	// resumes into the second page.
	otherArt := registry.Artifact{Ecosystem: "npm", Name: "right-pad", Version: "1.0.0"}
	otherKey := tenant.ID + "/" + otherArt.CacheKey()
	if err := catalogStore.RecordCache(ctx, tenant.ID, otherKey, otherArt, 10, "s256", "s1", "sri"); err != nil {
		t.Fatalf("RecordCache (other): %v", err)
	}
	page1, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Limit: 1})
	if err != nil {
		t.Fatalf("List (page 1): %v", err)
	}
	if len(page1.Records) != 1 || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("unexpected first page: %+v", page1)
	}
	page2, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Limit: 1, Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("List (page 2): %v", err)
	}
	if len(page2.Records) != 1 || page2.HasMore {
		t.Fatalf("unexpected second page: %+v", page2)
	}
	if page1.Records[0].Name == page2.Records[0].Name {
		t.Fatalf("expected the two pages to cover distinct artifacts, both returned %q", page1.Records[0].Name)
	}

	// ListPackages groups left-pad's two RecordCache calls above into a
	// single row with version_count 1 (both calls shared one
	// ecosystem+name+version, i.e. one storage key) — right-pad is a
	// second, distinct package.
	pkgPage, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Limit: 1})
	if err != nil {
		t.Fatalf("ListPackages (page 1): %v", err)
	}
	if len(pkgPage.Records) != 1 || !pkgPage.HasMore || pkgPage.NextCursor == "" {
		t.Fatalf("unexpected first package page: %+v", pkgPage)
	}
	pkgPage2, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Limit: 1, Cursor: pkgPage.NextCursor})
	if err != nil {
		t.Fatalf("ListPackages (page 2): %v", err)
	}
	if len(pkgPage2.Records) != 1 || pkgPage2.HasMore {
		t.Fatalf("unexpected second package page: %+v", pkgPage2)
	}
	if pkgPage.Records[0].Name == pkgPage2.Records[0].Name {
		t.Fatalf("expected the two package pages to cover distinct packages, both returned %q", pkgPage.Records[0].Name)
	}

	// Add a second version of left-pad and confirm ListPackages reports
	// version_count 2 and download_count summed across both versions,
	// while ListVersions returns both, most-recently-cached first.
	art2 := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.4.0"}
	key2 := tenant.ID + "/" + art2.CacheKey()
	if err := catalogStore.RecordCache(ctx, tenant.ID, key2, art2, 4096, "sha256hex-v3", "sha1hex-v3", "sha512-sri-v3"); err != nil {
		t.Fatalf("RecordCache (left-pad 1.4.0): %v", err)
	}

	leftPadPkg, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Name: "left-pad"})
	if err != nil {
		t.Fatalf("ListPackages (left-pad): %v", err)
	}
	if len(leftPadPkg.Records) != 1 || leftPadPkg.Records[0].VersionCount != 2 || leftPadPkg.Records[0].DownloadCount != 4 {
		t.Fatalf("unexpected left-pad package summary: %+v", leftPadPkg.Records)
	}

	versions, err := catalogStore.ListVersions(ctx, tenant.ID, "npm", "left-pad", catalog.ListFilter{})
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if len(versions.Records) != 2 || versions.HasMore {
		t.Fatalf("unexpected versions page: %+v", versions)
	}
	if versions.Records[0].Version != "1.4.0" || versions.Records[1].Version != "1.3.0" {
		t.Fatalf("expected most-recently-cached version first, got %+v", versions.Records)
	}

	// A Terraform provider cached under two platforms for the same
	// version — e.g. `terraform init` on Linux, then again on macOS —
	// produces two distinct rows (different Path, since Path is the
	// whole opaque per-platform upstream URL) that still share one
	// version. ListPackages' version_count must count the version once,
	// not once per platform; ListVersions must return both rows with
	// their real Platform label, not require a reader to parse one out
	// of Path.
	linuxProvider := registry.Artifact{
		Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "3.9.0",
		Path:     "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_linux_amd64.zip",
		Platform: "linux_amd64",
	}
	darwinProvider := registry.Artifact{
		Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "3.9.0",
		Path:     "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_arm64.zip",
		Platform: "darwin_arm64",
	}
	if err := catalogStore.RecordCache(ctx, tenant.ID, tenant.ID+"/"+linuxProvider.CacheKey(), linuxProvider, 100, "s256-linux", "s1-linux", "sri-linux"); err != nil {
		t.Fatalf("RecordCache (random, linux_amd64): %v", err)
	}
	if err := catalogStore.RecordCache(ctx, tenant.ID, tenant.ID+"/"+darwinProvider.CacheKey(), darwinProvider, 100, "s256-darwin", "s1-darwin", "sri-darwin"); err != nil {
		t.Fatalf("RecordCache (random, darwin_arm64): %v", err)
	}

	randomPkg, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "terraform", Name: "providers/hashicorp/random"})
	if err != nil {
		t.Fatalf("ListPackages (random): %v", err)
	}
	if len(randomPkg.Records) != 1 || randomPkg.Records[0].VersionCount != 1 {
		t.Fatalf("expected one package with version_count 1 (two platforms, one version), got %+v", randomPkg.Records)
	}

	randomVersions, err := catalogStore.ListVersions(ctx, tenant.ID, "terraform", "providers/hashicorp/random", catalog.ListFilter{})
	if err != nil {
		t.Fatalf("ListVersions (random): %v", err)
	}
	if len(randomVersions.Records) != 2 {
		t.Fatalf("expected both platform rows, got %+v", randomVersions.Records)
	}
	gotPlatforms := map[string]bool{randomVersions.Records[0].Platform: true, randomVersions.Records[1].Platform: true}
	if !gotPlatforms["linux_amd64"] || !gotPlatforms["darwin_arm64"] {
		t.Fatalf("expected both platform labels present, got %+v", randomVersions.Records)
	}

	// The package browser's search qualifiers (see
	// web/src/app/lib/search-query.ts) layer onto everything RecordCache'd
	// above: version/sha exact-or-substring matches, ecosystem OR/negation,
	// an exact platform match, and a size range.
	versionFiltered, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", Version: "1.4"})
	if err != nil {
		t.Fatalf("ListPackages (version filter): %v", err)
	}
	if len(versionFiltered.Records) != 1 || versionFiltered.Records[0].Name != "left-pad" {
		t.Fatalf("expected version:1.4 to match only left-pad (its 1.4.0 row), got %+v", versionFiltered.Records)
	}

	notNameFiltered, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", NotName: "right-pad"})
	if err != nil {
		t.Fatalf("ListPackages (not_name filter): %v", err)
	}
	for _, r := range notNameFiltered.Records {
		if r.Name == "right-pad" {
			t.Fatalf("expected -name:right-pad to exclude it, got %+v", notNameFiltered.Records)
		}
	}

	orEcosystem, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm,terraform"})
	if err != nil {
		t.Fatalf("ListPackages (ecosystem OR filter): %v", err)
	}
	gotEcosystems := map[string]bool{}
	for _, r := range orEcosystem.Records {
		gotEcosystems[r.Ecosystem] = true
	}
	if !gotEcosystems["npm"] || !gotEcosystems["terraform"] {
		t.Fatalf("expected ecosystem:npm,terraform to match both, got %+v", orEcosystem.Records)
	}

	platformFiltered, err := catalogStore.ListVersions(ctx, tenant.ID, "terraform", "providers/hashicorp/random", catalog.ListFilter{Platform: "linux_amd64"})
	if err != nil {
		t.Fatalf("ListVersions (platform filter): %v", err)
	}
	if len(platformFiltered.Records) != 1 || platformFiltered.Records[0].Platform != "linux_amd64" {
		t.Fatalf("expected platform:linux_amd64 to return only the linux row, got %+v", platformFiltered.Records)
	}

	shaFiltered, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{SHA: "sha256hex-v2"})
	if err != nil {
		t.Fatalf("List (sha filter): %v", err)
	}
	if len(shaFiltered.Records) != 1 || shaFiltered.Records[0].Name != "left-pad" || shaFiltered.Records[0].Version != "1.3.0" {
		t.Fatalf("expected sha:sha256hex-v2 to match left-pad's re-populated 1.3.0 row, got %+v", shaFiltered.Records)
	}

	minSize := int64(4000)
	sizeFiltered, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", MinSizeBytes: &minSize})
	if err != nil {
		t.Fatalf("List (min_size_bytes filter): %v", err)
	}
	if len(sizeFiltered.Records) != 1 || sizeFiltered.Records[0].Version != "1.4.0" {
		t.Fatalf("expected min_size_bytes:4000 to match only left-pad's 4096-byte 1.4.0 row, got %+v", sizeFiltered.Records)
	}

	// ListPackages' size/download bounds must apply to the package's
	// aggregate (max(size_bytes), sum(download_count) — the same values
	// PackageSummary reports), not to each underlying row: a Terraform
	// provider's real platform archive is cached alongside tiny
	// SHA256SUMS/.sig sidecar rows sharing its name, and a naive
	// pre-GROUP-BY WHERE would let a package with a 10MB archive slip
	// under "size:<6mb" just because its 500-byte sidecar qualifies.
	hugeArchive := registry.Artifact{
		Ecosystem: "terraform", Name: "providers/hashicorp/huge", Version: "1.0.0",
		Path:     "https://releases.hashicorp.com/terraform-provider-huge/1.0.0/terraform-provider-huge_1.0.0_linux_amd64.zip",
		Platform: "linux_amd64",
	}
	tinySidecar := registry.Artifact{
		Ecosystem: "terraform", Name: "providers/hashicorp/huge", Version: "1.0.0",
		Path: "https://releases.hashicorp.com/terraform-provider-huge/1.0.0/terraform-provider-huge_1.0.0_SHA256SUMS",
	}
	if err := catalogStore.RecordCache(ctx, tenant.ID, tenant.ID+"/"+hugeArchive.CacheKey(), hugeArchive, 10_000_000, "s256-huge", "s1-huge", "sri-huge"); err != nil {
		t.Fatalf("RecordCache (huge archive): %v", err)
	}
	if err := catalogStore.RecordCache(ctx, tenant.ID, tenant.ID+"/"+tinySidecar.CacheKey(), tinySidecar, 500, "s256-sidecar", "s1-sidecar", "sri-sidecar"); err != nil {
		t.Fatalf("RecordCache (tiny sidecar): %v", err)
	}

	sixMB := int64(6 * 1024 * 1024)
	hugePkgUnderBound, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "terraform", Name: "providers/hashicorp/huge", MaxSizeBytes: &sixMB})
	if err != nil {
		t.Fatalf("ListPackages (max_size_bytes, huge package): %v", err)
	}
	if len(hugePkgUnderBound.Records) != 0 {
		t.Fatalf("expected max_size_bytes:6MB to exclude the package whose real archive is 10MB (only its 500-byte sidecar qualifies), got %+v", hugePkgUnderBound.Records)
	}

	fifteenMB := int64(15 * 1024 * 1024)
	hugePkgOverBound, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "terraform", Name: "providers/hashicorp/huge", MaxSizeBytes: &fifteenMB})
	if err != nil {
		t.Fatalf("ListPackages (max_size_bytes, huge package, wide bound): %v", err)
	}
	if len(hugePkgOverBound.Records) != 1 {
		t.Fatalf("expected max_size_bytes:15MB to include the package (10MB archive fits), got %+v", hugePkgOverBound.Records)
	}

	// The row-level filter List/ListVersions use is unaffected — it still
	// finds exactly the small sidecar row by size, same as ever.
	hugeVersionsFiltered, err := catalogStore.ListVersions(ctx, tenant.ID, "terraform", "providers/hashicorp/huge", catalog.ListFilter{MaxSizeBytes: &sixMB})
	if err != nil {
		t.Fatalf("ListVersions (max_size_bytes, huge package): %v", err)
	}
	if len(hugeVersionsFiltered.Records) != 1 || hugeVersionsFiltered.Records[0].SizeBytes != 500 {
		t.Fatalf("expected max_size_bytes:6MB to return only the 500-byte sidecar row, got %+v", hugeVersionsFiltered.Records)
	}

	longAgo := time.Now().Add(-time.Hour)
	nothingYet, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", CachedBefore: &longAgo})
	if err != nil {
		t.Fatalf("List (cached_before filter): %v", err)
	}
	if len(nothingYet.Records) != 0 {
		t.Fatalf("expected cached_before:1h-ago to match nothing (everything above was just cached), got %+v", nothingYet.Records)
	}
	everything, err := catalogStore.List(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "npm", CachedAfter: &longAgo})
	if err != nil {
		t.Fatalf("List (cached_after filter): %v", err)
	}
	if len(everything.Records) != 3 {
		t.Fatalf("expected cached_after:1h-ago to match all 3 npm rows cached above, got %+v", everything.Records)
	}

	// Organization settings override the tenant's own on conflict.
	if err := tenancyStore.SetTenantSettings(ctx, tenant.ID, map[string]any{"max_blob_mb": float64(500)}); err != nil {
		t.Fatalf("SetTenantSettings: %v", err)
	}
	if err := orgStore.SetSettings(ctx, organization.ID, map[string]any{"max_blob_mb": float64(100)}); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	effective, err := tenancy.EffectiveSettings(ctx, tenancyStore, orgStore, tenant.ID)
	if err != nil {
		t.Fatalf("EffectiveSettings: %v", err)
	}
	if effective["max_blob_mb"] != float64(100) {
		t.Fatalf("expected the organization's setting to win, got %+v", effective)
	}

	// A Docker mirror registry round-trips through the store.
	up, err := registryStore.Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
		Slug: "dh-" + uniqueSlug(), DisplayName: "docker-hub", UpstreamURL: "https://registry-1.docker.io",
	})
	if err != nil {
		t.Fatalf("Create registry: %v", err)
	}
	got, err := registryStore.GetByHostname(ctx, up.Hostname)
	if err != nil || got.ID != up.ID {
		t.Fatalf("GetByHostname: %v, %+v", err, got)
	}

	// The "upstream:" search qualifier matches by the display name of the
	// tenant's mirror registry, joined through cached_artifacts.upstream_id —
	// only docker/helm rows carry a real one, so this is exercised with a
	// docker artifact cached via `up`.
	dockerArt := registry.Artifact{Ecosystem: "docker", Name: "library/nginx", Path: "manifests/latest", UpstreamID: up.ID}
	if err := catalogStore.RecordCache(ctx, tenant.ID, tenant.ID+"/"+dockerArt.CacheKey(), dockerArt, 50, "s256-nginx", "s1-nginx", "sri-nginx"); err != nil {
		t.Fatalf("RecordCache (nginx via upstream): %v", err)
	}
	upstreamFiltered, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Upstream: "docker-hub"})
	if err != nil {
		t.Fatalf("ListPackages (upstream filter): %v", err)
	}
	if len(upstreamFiltered.Records) != 1 || upstreamFiltered.Records[0].Name != "library/nginx" {
		t.Fatalf("expected upstream:docker-hub to match the nginx row cached via that upstream, got %+v", upstreamFiltered.Records)
	}
	notUpstreamFiltered, err := catalogStore.ListPackages(ctx, tenant.ID, catalog.ListFilter{Ecosystem: "docker", NotUpstream: "docker-hub"})
	if err != nil {
		t.Fatalf("ListPackages (not_upstream filter): %v", err)
	}
	if len(notUpstreamFiltered.Records) != 0 {
		t.Fatalf("expected -upstream:docker-hub to exclude the nginx row, got %+v", notUpstreamFiltered.Records)
	}

	// A tenant's bucket round-trips through the store, and external_id
	// survives an update — see bucket.Store.SetBucket's doc on why it's
	// deliberately excluded from the upsert's Set(...) chain.
	if _, err := bucketStore.GetBucket(ctx, tenant.ID); !errors.Is(err, bucket.ErrNotFound) {
		t.Fatalf("expected ErrNotFound before any bucket is configured, got %v", err)
	}
	b1, err := bucketStore.SetBucket(ctx, tenant.ID, bucket.SetBucketParams{
		Bucket: "acme-cache", Region: "us-east-1",
		AuthMode: bucket.AuthModeAssumeRole, RoleARN: "arn:aws:iam::123456789012:role/acme-kurra",
	})
	if err != nil {
		t.Fatalf("SetBucket: %v", err)
	}
	if b1.ExternalID == "" {
		t.Fatal("expected SetBucket to generate an external_id")
	}
	b2, err := bucketStore.SetBucket(ctx, tenant.ID, bucket.SetBucketParams{
		Bucket: "acme-cache-renamed", Region: "us-west-2",
		AuthMode: bucket.AuthModeAssumeRole, RoleARN: "arn:aws:iam::123456789012:role/acme-kurra",
	})
	if err != nil {
		t.Fatalf("SetBucket (update): %v", err)
	}
	if b2.ExternalID != b1.ExternalID {
		t.Fatalf("expected external_id to survive an update, got %q, want %q", b2.ExternalID, b1.ExternalID)
	}
	if b2.Name != "acme-cache-renamed" || b2.Region != "us-west-2" {
		t.Fatalf("expected bucket/region to update, got %+v", b2)
	}
	got2, err := bucketStore.GetBucket(ctx, tenant.ID)
	if err != nil || got2 != b2 {
		t.Fatalf("GetBucket: %v, %+v", err, got2)
	}

	// Switching a bucket to AuthModeStatic (a self-hosted MinIO/RustFS
	// endpoint, no AWS account at all) persists the secret encrypted —
	// ResolveBucket recovers the plaintext, GetBucket/the raw row never
	// carry it.
	b3, err := bucketStore.SetBucket(ctx, tenant.ID, bucket.SetBucketParams{
		Bucket: "acme-cache", Region: "us-east-1",
		AuthMode: bucket.AuthModeStatic, Endpoint: "http://minio.internal:9000", ForcePathStyle: true,
		AccessKeyID: "AKIAEXAMPLE", SecretAccessKey: "s3cr3t",
	})
	if err != nil {
		t.Fatalf("SetBucket (static): %v", err)
	}
	if b3.AccessKeyID != "AKIAEXAMPLE" || b3.Endpoint != "http://minio.internal:9000" {
		t.Fatalf("unexpected static bucket metadata: %+v", b3)
	}
	resolvedBucket, err := bucketStore.ResolveBucket(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("ResolveBucket: %v", err)
	}
	if resolvedBucket.SecretAccessKey != "s3cr3t" {
		t.Fatalf("expected ResolveBucket to decrypt the secret, got %q", resolvedBucket.SecretAccessKey)
	}

	if err := bucketStore.DeleteBucket(ctx, tenant.ID); err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	if _, err := bucketStore.GetBucket(ctx, tenant.ID); !errors.Is(err, bucket.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// A browser session (internal/session) round-trips through the
	// store, resolving to the live membership role rather than one
	// cached at creation — see session.Store.Verify's doc.
	plaintext, sess, err := sessionStore.Create(ctx, user.ID, tenant.ID, "test-agent", "127.0.0.1", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create: %v", err)
	}
	if plaintext == "" || sess.UserID != user.ID || sess.TenantID != tenant.ID {
		t.Fatalf("unexpected session: %+v", sess)
	}
	sessionPrincipal, err := sessionStore.Verify(ctx, plaintext)
	if err != nil {
		t.Fatalf("session Verify: %v", err)
	}
	if sessionPrincipal.TenantID != tenant.ID || sessionPrincipal.UserID != user.ID || sessionPrincipal.Role != tenancy.RoleAdmin {
		t.Fatalf("unexpected session principal: %+v", sessionPrincipal)
	}
	if sessionPrincipal.OrganizationID != organization.ID {
		t.Fatalf("expected session Verify to resolve OrganizationID via the tenants join, got %q, want %q", sessionPrincipal.OrganizationID, organization.ID)
	}

	// An idle-expired session (idleTimeout elapsed since last_seen_at)
	// is invalid even though its absolute maxLifetime hasn't passed.
	idlePlaintext, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "", "", time.Hour, time.Millisecond, time.Time{})
	if err != nil {
		t.Fatalf("session Create (idle): %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := sessionStore.Verify(ctx, idlePlaintext); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession for an idle-expired session, got %v", err)
	}

	// An absolute-expired session (maxLifetime elapsed) is invalid
	// regardless of idleTimeout.
	expiredPlaintext, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "", "", -time.Minute, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create (expired): %v", err)
	}
	if _, err := sessionStore.Verify(ctx, expiredPlaintext); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession for an absolute-expired session, got %v", err)
	}

	if err := sessionStore.Revoke(ctx, plaintext); err != nil {
		t.Fatalf("session Revoke: %v", err)
	}
	if _, err := sessionStore.Verify(ctx, plaintext); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession after revoke, got %v", err)
	}

	// RevokeAllForUser ends every live session for that user — create
	// two, then confirm both die together.
	p1, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "", "", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create (p1): %v", err)
	}
	p2, _, err := sessionStore.Create(ctx, user.ID, tenant.ID, "", "", time.Hour, time.Hour, time.Time{})
	if err != nil {
		t.Fatalf("session Create (p2): %v", err)
	}
	if err := sessionStore.RevokeAllForUser(ctx, user.ID); err != nil {
		t.Fatalf("RevokeAllForUser: %v", err)
	}
	if _, err := sessionStore.Verify(ctx, p1); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("expected p1 invalid after RevokeAllForUser, got %v", err)
	}
	if _, err := sessionStore.Verify(ctx, p2); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("expected p2 invalid after RevokeAllForUser, got %v", err)
	}

	// A GitHub identity (internal/githubauth) round-trips through the
	// store: first login creates it with the profile fetched from
	// GET /user, a later login (a renamed handle, say) refreshes it via
	// UpdateProfile rather than leaving the row stale. externalID is
	// uniquified the same way every slug/hostname above is — a literal
	// like "42" would collide with a leftover row from this test's own
	// previous run against a persistent (not per-run-fresh) dev-db.
	githubStore := githubauthpg.New(database)
	externalID := uniqueSlug()
	if identities, err := githubStore.ListIdentitiesBySubject(ctx, externalID); err != nil || len(identities) != 0 {
		t.Fatalf("expected no identities before any GitHub login, got (%+v, %v)", identities, err)
	}
	ghIdentity, err := githubStore.CreateIdentity(ctx, externalID, user.ID, organization.ID, githubauth.Profile{Login: "octocat", Name: "The Octocat", AvatarURL: "https://example.com/a.png"})
	if err != nil {
		t.Fatalf("github CreateIdentity: %v", err)
	}
	if ghIdentity.ExternalLogin != "octocat" || ghIdentity.Name != "The Octocat" || ghIdentity.AvatarURL != "https://example.com/a.png" {
		t.Fatalf("unexpected created github identity: %+v", ghIdentity)
	}
	if err := githubStore.UpdateProfile(ctx, externalID, githubauth.Profile{Login: "octocat-renamed", Name: "The Octocat", AvatarURL: "https://example.com/a.png"}); err != nil {
		t.Fatalf("github UpdateProfile: %v", err)
	}
	identities, err := githubStore.ListIdentitiesBySubject(ctx, externalID)
	if err != nil || len(identities) != 1 {
		t.Fatalf("github ListIdentitiesBySubject (after update): %v, %+v", err, identities)
	}
	ghIdentity = identities[0]
	if ghIdentity.ExternalLogin != "octocat-renamed" || ghIdentity.TenancyUserID != user.ID {
		t.Fatalf("expected refreshed login to persist, got %+v", ghIdentity)
	}

}

// TestRBACSystemRoles_AssignableThroughStore is the regression test for
// Go-level validation accepting a role name the database then rejects at
// insert time (as happened when a `membership_role` enum lagged the role
// names the admin API accepted). Every one of the five seeded system
// roles must round-trip through both CreateToken and AddMembership.
func TestRBACSystemRoles_AssignableThroughStore(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	orgStore := orgpg.New(database)
	rbacStore := rbacpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	tokenStore := authpg.New(database, rbacStore)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	roles := []tenancy.Role{
		tenancy.RoleAdmin,
		tenancy.RolePublisher,
		tenancy.RoleReader,
		tenancy.RoleAuditor,
		tenancy.RoleSecurityManager,
	}
	for _, role := range roles {
		role := role
		t.Run(string(role), func(t *testing.T) {
			user, err := tenancyStore.CreateUser(ctx, organization.ID, string(role)+"@example.com")
			if err != nil {
				t.Fatalf("CreateUser: %v", err)
			}

			membership, err := tenancyStore.AddMembership(ctx, user.ID, tenant.ID, role)
			if err != nil {
				t.Fatalf("AddMembership(%s): %v", role, err)
			}
			if membership.Role != role {
				t.Fatalf("AddMembership(%s): got role %s", role, membership.Role)
			}
			got, err := tenancyStore.GetMembership(ctx, user.ID, tenant.ID)
			if err != nil || got.Role != role {
				t.Fatalf("GetMembership(%s): %v, %+v", role, err, got)
			}
			assertRoleIDWired(ctx, t, database, "memberships", "user_id = ? AND tenant_id = ?", []any{user.ID, tenant.ID}, role)

			token, err := tokenStore.CreateToken(ctx, tenant.ID, "ci-"+string(role), role, user.ID)
			if err != nil {
				t.Fatalf("CreateToken(%s): %v", role, err)
			}
			if token.Role != role {
				t.Fatalf("CreateToken(%s): got role %s", role, token.Role)
			}
			principal, err := tokenStore.VerifyToken(ctx, token.Plaintext)
			if err != nil {
				t.Fatalf("VerifyToken(%s): %v", role, err)
			}
			if principal.Role != role {
				t.Fatalf("VerifyToken(%s): got role %s", role, principal.Role)
			}
			assertRoleIDWired(ctx, t, database, "api_tokens", "id = ?", []any{token.ID}, role)
		})
	}
}

// TestRBACPermissionCatalog_SeededAndBundled checks the RBAC migrations
// actually seeded the permission catalog and every system role's
// permission bundle — not just that the tables exist.
func TestRBACPermissionCatalog_SeededAndBundled(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)

	cases := []struct {
		role        tenancy.Role
		mustContain []string
		mustNotHave []string
	}{
		{role: tenancy.RoleAdmin, mustContain: []string{"users:write", "oci:publish", "governance:read", "governance:write", "roles:read", "roles:write", "tokens:self", "bucket:test", "service_principals:read", "service_principals:write", "workload_identity:read", "workload_identity:write"}, mustNotHave: []string{"org_workload_identity:read"}},
		{role: tenancy.RoleReader, mustContain: []string{"artifacts:read", "registries:read", "oci:pull", "tokens:self"}, mustNotHave: []string{"registries:admin", "oci:publish", "settings:read", "usage:read", "users:read", "governance:read", "governance:write", "roles:read", "roles:write", "service_principals:read", "service_principals:write", "workload_identity:read"}},
		{role: tenancy.RolePublisher, mustContain: []string{"artifacts:read", "oci:publish", "npm:publish", "registries:read", "tokens:self"}, mustNotHave: []string{"bucket:write", "bucket:test", "credentials:write", "registries:admin", "users:write", "settings:read", "settings:write", "usage:read", "npm:delete", "governance:read", "governance:write", "roles:read", "roles:write", "service_principals:read", "service_principals:write"}},
		{role: tenancy.RoleAuditor, mustContain: []string{"usage:read", "sbom:read", "governance:read", "roles:read", "registries:read", "credentials:read", "users:read", "service_principals:read", "workload_identity:read"}, mustNotHave: []string{"oci:pull", "npm:pull", "tokens:self", "governance:write", "roles:write", "service_principals:write", "workload_identity:write"}},
		{role: tenancy.RoleSecurityManager, mustContain: []string{"governance:read", "governance:write", "sbom:retry", "settings:read", "registries:read", "workload_identity:read"}, mustNotHave: []string{"registries:admin", "roles:read", "roles:write", "users:read", "credentials:read", "bucket:read", "network_allowlist:write", "workload_identity:write", "service_principals:read", "service_principals:write"}},
	}
	for _, tc := range cases {
		t.Run(string(tc.role), func(t *testing.T) {
			role, err := rbacStore.GetSystemRoleByName(ctx, string(tc.role))
			if err != nil {
				t.Fatalf("GetSystemRoleByName(%s): %v", tc.role, err)
			}
			perms, err := rbacStore.PermissionsForRole(ctx, role.ID)
			if err != nil {
				t.Fatalf("PermissionsForRole(%s): %v", tc.role, err)
			}
			for _, want := range tc.mustContain {
				if _, ok := perms[want]; !ok {
					t.Errorf("%s: expected permission %q, got %v", tc.role, want, perms)
				}
			}
			for _, unwanted := range tc.mustNotHave {
				if _, ok := perms[unwanted]; ok {
					t.Errorf("%s: unexpected permission %q", tc.role, unwanted)
				}
			}
		})
	}
}

// TestRBACRegistryPermissions_RoleGrants pins which system roles hold the
// registry and per-registry access permissions. auditor and
// security_manager must hold none of them.
func TestRBACRegistryPermissions_RoleGrants(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	all := []string{
		"registries:admin", "registries:hard_delete", "npm:delete",
		"oci:pull", "helm:pull", "helm:publish",
	}
	want := map[tenancy.Role][]string{
		tenancy.RoleAdmin:           all,
		tenancy.RolePublisher:       {"oci:pull", "helm:pull", "helm:publish"},
		tenancy.RoleReader:          {"oci:pull", "helm:pull"},
		tenancy.RoleAuditor:         nil,
		tenancy.RoleSecurityManager: nil,
	}
	for role, granted := range want {
		t.Run(string(role), func(t *testing.T) {
			r, err := rbacStore.GetSystemRoleByName(ctx, string(role))
			if err != nil {
				t.Fatalf("GetSystemRoleByName(%s): %v", role, err)
			}
			perms, err := rbacStore.PermissionsForRole(ctx, r.ID)
			if err != nil {
				t.Fatalf("PermissionsForRole(%s): %v", role, err)
			}
			grantedSet := map[string]bool{}
			for _, k := range granted {
				grantedSet[k] = true
			}
			for _, k := range all {
				_, has := perms[k]
				if has != grantedSet[k] {
					t.Errorf("%s: permission %q held = %v, want %v", role, k, has, grantedSet[k])
				}
			}
		})
	}
}

// Every ecosystem's delete permission is seeded as a registry-scoped delete
// and held by the built-in admin role only.
func TestRBACDeletePermissions_AdminOnly(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var deletes []string
	for _, e := range rbac.Catalog() {
		if e.Class == rbac.ClassDelete {
			deletes = append(deletes, string(e.Key))
		}
	}
	if len(deletes) != 14 {
		t.Fatalf("delete permissions = %v, want one per ecosystem", deletes)
	}
	var rows []struct {
		Key       string `bun:"key"`
		VerbClass string `bun:"verb_class"`
		Scope     string `bun:"scope"`
	}
	if err := database.NewRaw("SELECT key, verb_class, scope FROM permissions WHERE key IN (?)", bun.In(deletes)).Scan(ctx, &rows); err != nil {
		t.Fatalf("select permissions: %v", err)
	}
	if len(rows) != len(deletes) {
		t.Fatalf("seeded delete permissions = %+v, want %v", rows, deletes)
	}
	for _, r := range rows {
		if r.VerbClass != "delete" || r.Scope != "registry" {
			t.Errorf("%s: verb_class/scope = %s/%s, want delete/registry", r.Key, r.VerbClass, r.Scope)
		}
	}

	rbacStore := rbacpg.New(database)
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RolePublisher, tenancy.RoleReader, tenancy.RoleAuditor, tenancy.RoleSecurityManager} {
		r, err := rbacStore.GetSystemRoleByName(ctx, string(role))
		if err != nil {
			t.Fatalf("GetSystemRoleByName(%s): %v", role, err)
		}
		perms, err := rbacStore.PermissionsForRole(ctx, r.ID)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", role, err)
		}
		for _, k := range deletes {
			if _, has := perms[k]; has != (role == tenancy.RoleAdmin) {
				t.Errorf("%s: permission %q held = %v", role, k, has)
			}
		}
	}
}

// TestRBACPermissions_GoConstantsMatchSeededCatalog is the mechanical
// drift check: rbac.AllPermissions() (the typed Go constants
// in internal/rbac) must name exactly the same set of keys as the
// migration's seeded permissions table — both directions, so neither a
// constant with no matching DB row nor a DB row with no matching
// constant can slip in unnoticed.
func TestRBACPermissions_GoConstantsMatchSeededCatalog(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var all []string
	if err := database.NewSelect().Table("permissions").Column("key").Scan(ctx, &all); err != nil {
		t.Fatalf("select permissions.key: %v", err)
	}
	seeded := withoutEnterpriseOnly(all)
	seededSet := make(map[string]struct{}, len(seeded))
	for _, k := range seeded {
		seededSet[k] = struct{}{}
	}

	constants := rbac.AllPermissions()
	constantSet := make(map[string]struct{}, len(constants))
	for _, p := range constants {
		constantSet[string(p)] = struct{}{}
	}

	for k := range seededSet {
		if _, ok := constantSet[k]; !ok {
			t.Errorf("seeded permission %q has no matching rbac.Permission constant", k)
		}
	}
	for k := range constantSet {
		if _, ok := seededSet[k]; !ok {
			t.Errorf("rbac.Permission constant %q has no matching seeded permissions.key row", k)
		}
	}
	if len(seeded) != len(constants) {
		t.Errorf("seeded %d permissions, rbac.AllPermissions() has %d — duplicate constant or duplicate seed row", len(seeded), len(constants))
	}
}

// enterpriseOnlyClassification is how the saas-only keys, absent from the Go
// catalog, must be classified when their migration ran.
var enterpriseOnlyClassification = map[string][2]string{
	"billing:read":  {"read", "org"},
	"billing:write": {"write", "org"},
}

// withoutEnterpriseOnly drops the saas-only keys, which a database shared with
// an enterprise build has seeded.
func withoutEnterpriseOnly(keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if _, ok := enterpriseOnlyClassification[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

// Every seeded permission row carries the verb_class and scope the Go
// catalog gives its key, and the store returns them.
func TestRBACPermissions_ClassificationMatchesCatalog(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var rows []struct {
		Key       string `bun:"key"`
		VerbClass string `bun:"verb_class"`
		Scope     string `bun:"scope"`
	}
	if err := database.NewSelect().Table("permissions").Column("key", "verb_class", "scope").Scan(ctx, &rows); err != nil {
		t.Fatalf("select permissions: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("no seeded permissions")
	}
	for _, r := range rows {
		got := [2]string{r.VerbClass, r.Scope}
		if e, ok := rbac.Lookup(r.Key); ok {
			if want := [2]string{string(e.Class), string(e.Scope)}; got != want {
				t.Errorf("%s: verb_class/scope = %v, want %v", r.Key, got, want)
			}
		} else if want, ok := enterpriseOnlyClassification[r.Key]; ok {
			if got != want {
				t.Errorf("%s: verb_class/scope = %v, want %v", r.Key, got, want)
			}
		} else {
			t.Errorf("seeded permission %q is in neither the Go catalog nor the known enterprise-only keys", r.Key)
		}
	}

	infos, err := rbacpg.New(database).ListPermissions(ctx)
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	for _, p := range infos {
		e, ok := rbac.Lookup(p.Key)
		if !ok {
			continue
		}
		if p.VerbClass != e.Class || p.Scope != e.Scope || p.RegistryScoped != (e.Scope == rbac.ScopeRegistry) {
			t.Errorf("ListPermissions %s = %s/%s registry_scoped=%v, want %s/%s", p.Key, p.VerbClass, p.Scope, p.RegistryScoped, e.Class, e.Scope)
		}
	}

	if _, err := database.ExecContext(ctx,
		"INSERT INTO permissions (key, description) VALUES ('unclassified:test', 'x')"); err == nil {
		_, _ = database.ExecContext(ctx, "DELETE FROM permissions WHERE key = 'unclassified:test'")
		t.Error("a permission without verb_class/scope was accepted")
	}
	if _, err := database.ExecContext(ctx,
		"INSERT INTO permissions (key, description, verb_class, scope) VALUES ('badclass:test', 'x', 'manage', 'tenant')"); err == nil {
		_, _ = database.ExecContext(ctx, "DELETE FROM permissions WHERE key = 'badclass:test'")
		t.Error("a permission with an unknown verb_class was accepted")
	}
	if _, err := database.ExecContext(ctx,
		"INSERT INTO permissions (key, description, verb_class, scope) VALUES ('badscope:test', 'x', 'read', 'global')"); err == nil {
		_, _ = database.ExecContext(ctx, "DELETE FROM permissions WHERE key = 'badscope:test'")
		t.Error("a permission with an unknown scope was accepted")
	}
}

// enterpriseOnlyPermissions are keys seeded by enterprise migrations that sit
// outside the Go catalog; they appear in the admin bundle only when those
// migrations ran against the test database.
var enterpriseOnlyPermissions = map[string]bool{
	"billing:read":  true,
	"billing:write": true,
}

// systemRolePermissions returns the seeded permission keys of a system role.
func systemRolePermissions(ctx context.Context, t *testing.T, store rbac.Store, role string) map[string]struct{} {
	t.Helper()
	r, err := store.GetSystemRoleByName(ctx, role)
	if err != nil {
		t.Fatalf("GetSystemRoleByName(%s): %v", role, err)
	}
	perms, err := store.PermissionsForRole(ctx, r.ID)
	if err != nil {
		t.Fatalf("PermissionsForRole(%s): %v", role, err)
	}
	return perms
}

// The seeded admin role must hold every key of the Go catalog that is not
// org-scoped, and nothing else: org-scoped permissions come only from an
// organization role.
func TestRBACAdminHoldsFullCatalog(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	admin := systemRolePermissions(ctx, t, rbacpg.New(database), "admin")
	catalog := map[string]bool{}
	for _, p := range rbac.AllPermissions() {
		catalog[string(p)] = true
		_, held := admin[string(p)]
		if rbac.IsOrgScoped(string(p)) {
			if held {
				t.Errorf("seeded admin role holds org-scoped %q", p)
			}
			continue
		}
		if !held {
			t.Errorf("seeded admin role lacks catalog permission %q", p)
		}
	}
	for k := range admin {
		if !catalog[k] {
			t.Errorf("seeded admin role holds %q, which is not in the Go catalog", k)
		}
	}
}

// No role, system or custom, and no API token holds an org-scoped
// permission: those come only from an organization role. The org-scoped
// reads the organization roles use are seeded and classified.
func TestRBACNoTenantRoleOrTokenHoldsOrgScoped(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, table := range []string{"role_permissions", "api_token_permissions"} {
		var keys []string
		if err := database.NewRaw("SELECT DISTINCT t.permission_key FROM "+table+" t JOIN permissions p ON p.key = t.permission_key WHERE p.scope = 'org'").
			Scan(ctx, &keys); err != nil {
			t.Fatalf("select %s: %v", table, err)
		}
		if len(keys) != 0 {
			t.Errorf("%s holds org-scoped permissions %v", table, keys)
		}
	}

	var rows []struct {
		Key       string `bun:"key"`
		VerbClass string `bun:"verb_class"`
		Scope     string `bun:"scope"`
	}
	added := []string{"org_memberships:read", "sso_connections:read", "org_audit:read"}
	if err := database.NewRaw("SELECT key, verb_class, scope FROM permissions WHERE key IN (?)", bun.In(added)).Scan(ctx, &rows); err != nil {
		t.Fatalf("select permissions: %v", err)
	}
	if len(rows) != len(added) {
		t.Fatalf("seeded %+v, want %v", rows, added)
	}
	for _, r := range rows {
		if r.VerbClass != "read" || r.Scope != "org" {
			t.Errorf("%s: verb_class/scope = %s/%s, want read/org", r.Key, r.VerbClass, r.Scope)
		}
	}
}

// publisher is the publishing/CI role: it holds no configuration writes,
// while admin keeps them.
func TestRBACPublisherHoldsNoConfigurationWrites(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	store := rbacpg.New(database)
	publisher := systemRolePermissions(ctx, t, store, "publisher")
	admin := systemRolePermissions(ctx, t, store, "admin")
	for _, key := range []string{"bucket:write", "bucket:test", "credentials:write", "settings:write", "tokens:write"} {
		if _, ok := publisher[key]; ok {
			t.Errorf("publisher holds %q", key)
		}
		if _, ok := admin[key]; !ok {
			t.Errorf("admin lacks %q", key)
		}
	}
	for _, key := range []string{"oci:publish", "npm:publish", "artifacts:read", "tokens:self"} {
		if _, ok := publisher[key]; !ok {
			t.Errorf("publisher lacks %q", key)
		}
	}
}

// The in-memory test fixture must grant each system role exactly what the
// migrations seed, so tests wired to it enforce what production does.
func TestRBACFixtureBundlesMatchSeededRoles(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	seeded := rbacpg.New(database)
	fixture := rbactest.NewStore()
	for _, role := range []tenancy.Role{
		tenancy.RoleAdmin, tenancy.RoleReader, tenancy.RolePublisher,
		tenancy.RoleAuditor, tenancy.RoleSecurityManager,
	} {
		t.Run(string(role), func(t *testing.T) {
			want := systemRolePermissions(ctx, t, seeded, string(role))
			got := systemRolePermissions(ctx, t, fixture, string(role))
			for k := range want {
				if _, ok := got[k]; !ok && !enterpriseOnlyPermissions[k] {
					t.Errorf("%s: seeded in Postgres but missing from the rbactest fixture: %q", role, k)
				}
			}
			for k := range got {
				if _, ok := want[k]; !ok {
					t.Errorf("%s: in the rbactest fixture but not seeded in Postgres: %q", role, k)
				}
			}
		})
	}
}

// TestRBACCustomRoles_CRUD: CreateRole/UpdateRole/
// DeleteRole/ListRoles/GetRole/ResolveRoleForTenant against a real
// Postgres, including the error-translation contract (immutability, the
// FK-RESTRICT-on-delete-while-assigned case, duplicate names, an unknown
// permission key, and cross-tenant visibility) — not just that the
// happy path compiles.
func TestRBACCustomRoles_CRUD(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	authStore := authpg.New(database, rbacStore)

	org, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenantA, err := tenancyStore.CreateTenant(ctx, org.ID, "Acme A", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant (a): %v", err)
	}
	tenantB, err := tenancyStore.CreateTenant(ctx, org.ID, "Acme B", uniqueSlug())
	if err != nil {
		t.Fatalf("CreateTenant (b): %v", err)
	}

	// ListPermissions: the full catalog, not just a subset.
	perms, err := rbacStore.ListPermissions(ctx)
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	keys := make([]string, 0, len(perms))
	for _, p := range perms {
		keys = append(keys, p.Key)
	}
	if got := len(withoutEnterpriseOnly(keys)); got != len(rbac.AllPermissions()) {
		t.Fatalf("ListPermissions returned %d catalog entries, want %d", got, len(rbac.AllPermissions()))
	}

	// CreateRole, then confirm it round-trips through GetRole/ListRoles
	// and its permission bundle is exactly what was asked for.
	role, err := rbacStore.CreateRole(ctx, tenantA.ID, "deploy-bot", "CI deploy identity", []string{"oci:publish", "artifacts:read"})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if role.IsSystem {
		t.Fatal("CreateRole: a custom role must not come back is_system")
	}
	if role.TenantID == nil || *role.TenantID != tenantA.ID {
		t.Fatalf("CreateRole: tenant_id = %v, want %s", role.TenantID, tenantA.ID)
	}
	got, err := rbacStore.GetRole(ctx, role.ID)
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if got.Name != "deploy-bot" {
		t.Fatalf("GetRole: name = %q, want deploy-bot", got.Name)
	}
	bundle, err := rbacStore.PermissionsForRole(ctx, role.ID)
	if err != nil {
		t.Fatalf("PermissionsForRole: %v", err)
	}
	if len(bundle) != 2 {
		t.Fatalf("PermissionsForRole = %v, want exactly {oci:publish, artifacts:read}", bundle)
	}

	roles, err := rbacStore.ListRoles(ctx, tenantA.ID)
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	foundCustom := false
	for _, r := range roles {
		if r.ID == role.ID {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatal("ListRoles(tenantA) doesn't include the role just created for it")
	}
	if len(roles) < 6 { // 5 system roles + this one custom role
		t.Fatalf("ListRoles(tenantA) = %d roles, want at least 6 (5 system + 1 custom)", len(roles))
	}

	// ResolveRoleForTenant: the tenant-aware lookup task list item 1
	// added — must find the custom role by name for its own tenant, and
	// still resolve a system role name for any tenant.
	resolved, err := rbacStore.ResolveRoleForTenant(ctx, tenantA.ID, "deploy-bot")
	if err != nil || resolved.ID != role.ID {
		t.Fatalf("ResolveRoleForTenant(tenantA, deploy-bot) = %+v, %v, want role %s", resolved, err, role.ID)
	}
	if _, err := rbacStore.ResolveRoleForTenant(ctx, tenantB.ID, "deploy-bot"); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("ResolveRoleForTenant(tenantB, deploy-bot) = %v, want ErrNotFound — tenantB doesn't own this role", err)
	}
	resolvedSystem, err := rbacStore.ResolveRoleForTenant(ctx, tenantA.ID, "publisher")
	if err != nil || !resolvedSystem.IsSystem {
		t.Fatalf("ResolveRoleForTenant(tenantA, publisher) = %+v, %v, want the system role", resolvedSystem, err)
	}

	// Cross-tenant visibility: tenantB's own ListRoles must not include
	// tenantA's custom role ("never leak cross-tenant existence" rule,
	// enforced by the caller/handler in production, but ListRoles' own
	// tenant filter is the first line of defense).
	rolesB, err := rbacStore.ListRoles(ctx, tenantB.ID)
	if err != nil {
		t.Fatalf("ListRoles(tenantB): %v", err)
	}
	for _, r := range rolesB {
		if r.ID == role.ID {
			t.Fatal("ListRoles(tenantB) leaked tenantA's custom role")
		}
	}

	// Duplicate name within the same tenant.
	if _, err := rbacStore.CreateRole(ctx, tenantA.ID, "deploy-bot", "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Fatalf("CreateRole with a name already used in this tenant = %v, want ErrDuplicateName", err)
	}
	// A tenant *can* reuse a name another tenant already used for its own
	// custom role — uniqueness is per-tenant, not global.
	if _, err := rbacStore.CreateRole(ctx, tenantB.ID, "deploy-bot", "", nil); err != nil {
		t.Fatalf("CreateRole in a different tenant with the same name: %v, want success", err)
	}
	// Colliding with a *system* role name is refused regardless of
	// tenant — see CreateRole's doc for why.
	if _, err := rbacStore.CreateRole(ctx, tenantA.ID, "admin", "", nil); !errors.Is(err, rbac.ErrDuplicateName) {
		t.Fatalf("CreateRole named after a system role = %v, want ErrDuplicateName", err)
	}

	// Unknown permission key — the role_permissions FK, translated.
	if _, err := rbacStore.CreateRole(ctx, tenantA.ID, "bad-role", "", []string{"not:a-real-key"}); !errors.Is(err, rbac.ErrInvalidPermissionKey) {
		t.Fatalf("CreateRole with an unknown permission key = %v, want ErrInvalidPermissionKey", err)
	}
	// And the role itself must not have been left behind by the failed
	// create — the whole thing is one transaction.
	if _, err := rbacStore.ResolveRoleForTenant(ctx, tenantA.ID, "bad-role"); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("a role from a failed CreateRole leaked into the table: err = %v, want ErrNotFound", err)
	}

	// System roles are immutable — UpdateRole/DeleteRole
	// both refuse, at any tier, for either handle.
	systemAdmin, err := rbacStore.GetSystemRoleByName(ctx, "admin")
	if err != nil {
		t.Fatalf("GetSystemRoleByName(admin): %v", err)
	}
	if _, err := rbacStore.UpdateRole(ctx, systemAdmin.ID, "admin", "renamed", nil); !errors.Is(err, rbac.ErrImmutable) {
		t.Fatalf("UpdateRole(admin) = %v, want ErrImmutable", err)
	}
	if err := rbacStore.DeleteRole(ctx, systemAdmin.ID); !errors.Is(err, rbac.ErrImmutable) {
		t.Fatalf("DeleteRole(admin) = %v, want ErrImmutable", err)
	}

	// UpdateRole: full replace, not a merge — the old bundle must be
	// gone, only the new one present.
	updated, err := rbacStore.UpdateRole(ctx, role.ID, "deploy-bot", "renamed", []string{"npm:publish"})
	if err != nil {
		t.Fatalf("UpdateRole: %v", err)
	}
	if updated.Description != "renamed" {
		t.Fatalf("UpdateRole: description = %q, want renamed", updated.Description)
	}
	bundle, err = rbacStore.PermissionsForRole(ctx, role.ID)
	if err != nil {
		t.Fatalf("PermissionsForRole after update: %v", err)
	}
	if _, ok := bundle["npm:publish"]; !ok || len(bundle) != 1 {
		t.Fatalf("PermissionsForRole after UpdateRole = %v, want exactly {npm:publish}", bundle)
	}

	// DeleteRole while still assigned (role_id FK, RESTRICT)
	// must fail with ErrRoleInUse, not a raw 500-shaped error, and must
	// not have deleted the row. A membership is enough to prove this —
	// RevokeToken only sets revoked_at (the row, and its role_id FK
	// reference, stays), so a token can't be used to test "freed up
	// again" the way reassigning a membership's role_id can.
	user, err := tenancyStore.CreateUser(ctx, org.ID, "deploybot-holder@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenantA.ID, tenancy.Role("deploy-bot")); err != nil {
		t.Fatalf("AddMembership with a custom role: %v", err)
	}
	if err := rbacStore.DeleteRole(ctx, role.ID); !errors.Is(err, rbac.ErrRoleInUse) {
		t.Fatalf("DeleteRole while assigned = %v, want ErrRoleInUse", err)
	}
	if _, err := rbacStore.GetRole(ctx, role.ID); err != nil {
		t.Fatalf("GetRole after a refused delete: %v, want the role to still exist", err)
	}

	// Once nothing holds it any more, DeleteRole succeeds — reassign the
	// membership off it first (AddMembership's upsert), then delete.
	if _, err := tenancyStore.AddMembership(ctx, user.ID, tenantA.ID, tenancy.RoleReader); err != nil {
		t.Fatalf("AddMembership reassign off the custom role: %v", err)
	}
	if err := rbacStore.DeleteRole(ctx, role.ID); err != nil {
		t.Fatalf("DeleteRole once unassigned: %v", err)
	}

	// The same RESTRICT applies via api_tokens.role_id, a distinct FK
	// from memberships.role_id — a separate custom role, since the one
	// above is already gone. RevokeToken only sets revoked_at (the row,
	// and its role_id reference, stays), so there's no way to free this
	// one back up through the public Store surface — this only proves
	// the block, not a subsequent successful delete (already proven via
	// the membership case above).
	tokenRole, err := rbacStore.CreateRole(ctx, tenantA.ID, "deploy-bot-token", "", []string{"oci:publish"})
	if err != nil {
		t.Fatalf("CreateRole (tokenRole): %v", err)
	}
	if _, err := authStore.CreateToken(ctx, tenantA.ID, "deploy-token", tenancy.Role("deploy-bot-token"), user.ID); err != nil {
		t.Fatalf("CreateToken with a custom role: %v", err)
	}
	if err := rbacStore.DeleteRole(ctx, tokenRole.ID); !errors.Is(err, rbac.ErrRoleInUse) {
		t.Fatalf("DeleteRole while a token holds it = %v, want ErrRoleInUse", err)
	}
	if _, err := rbacStore.GetRole(ctx, role.ID); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("GetRole after delete = %v, want ErrNotFound", err)
	}

	// GetRole/UpdateRole/DeleteRole on a nonexistent id.
	if _, err := rbacStore.GetRole(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("GetRole(nonexistent) = %v, want ErrNotFound", err)
	}
	if _, err := rbacStore.UpdateRole(ctx, "00000000-0000-0000-0000-000000000000", "x", "", nil); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("UpdateRole(nonexistent) = %v, want ErrNotFound", err)
	}
	if err := rbacStore.DeleteRole(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, rbac.ErrNotFound) {
		t.Fatalf("DeleteRole(nonexistent) = %v, want ErrNotFound", err)
	}
}

// assertRoleIDWired confirms table's role_id column, for the row matched
// by whereClause/args, is non-null and points at role's system-role row
// — the regression test for:
// CreateToken/AddMembership must populate role_id on every new row
func assertRoleIDWired(ctx context.Context, t *testing.T, database *bun.DB, table, whereClause string, args []any, role tenancy.Role) {
	t.Helper()

	var roleID *string
	q := database.NewSelect().Table(table).Column("role_id").Where(whereClause, args...)
	if err := q.Scan(ctx, &roleID); err != nil {
		t.Fatalf("select %s.role_id: %v", table, err)
	}
	if roleID == nil {
		t.Fatalf("%s.role_id is null for role %s — not wired on create", table, role)
	}

	var wantID string
	if err := database.NewSelect().Table("roles").Column("id").
		Where("tenant_id IS NULL").Where("name = ?", string(role)).
		Scan(ctx, &wantID); err != nil {
		t.Fatalf("select roles.id for %s: %v", role, err)
	}
	if *roleID != wantID {
		t.Fatalf("%s.role_id = %s, want %s (the %s system role)", table, *roleID, wantID, role)
	}
}

func uniqueSlug() string {
	return "acme-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
