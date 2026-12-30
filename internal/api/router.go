// Package api is the HTTP layer: routing, auth, and ecosystem/admin
// handlers. See the architecture doc.
package api

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/docs/openapi"
	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/epss"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/homebrewpackage"
	"github.com/kurra-dev/kurra/internal/kev"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/ocibuild"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tombstones"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	"github.com/kurra-dev/kurra/internal/usage"
)

// MirrorDenier is reservations.Denier's lookup: whether a mirror registry of
// the tenant must refuse a package name.
type MirrorDenier interface {
	MirrorDenied(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string, addressing registries.Addressing) (reservations.Denial, error)
}

// NpmHosted serves the npm registries of kind hosted — see Deps.NpmHosted's
// doc. The Serve methods answer a GET for the resolved registry reg, a miss
// being a 404 and never a fall-through to a mirror. HandlePublish and
// HandleDelete are the full PUT/DELETE handlers (publish, deprecate,
// dist-tag add, unpublish, dist-tag rm) and read the registry from the
// request (RegistryFrom). The implementation (internal/npmhosted) imports
// this package, so the router reaches it through this interface rather than
// importing it.
type NpmHosted interface {
	// NpmAdmin is the removal, restore and purge side behind the admin API.
	NpmAdmin
	ServeTarball(c *gin.Context, reg registries.Registry, name, tarball string)
	ServeMetadata(c *gin.Context, reg registries.Registry, name string)
	ServeDistTagsList(c *gin.Context, reg registries.Registry, name string)
	// ServePing answers GET -/ping; ServeVisibility answers GET
	// -/package/{name}/visibility.
	ServePing(c *gin.Context)
	ServeVisibility(c *gin.Context, reg registries.Registry, name string)
	HandlePublish(c *gin.Context)
	HandleDelete(c *gin.Context)
	// HandlePost answers the POST routes of npm commands hosted registries
	// do not support (npm access, npm stage).
	HandlePost(c *gin.Context)
	// HandleUserLookup answers the user lookup `npm owner add/rm` starts
	// with: owners are not supported.
	HandleUserLookup(c *gin.Context)
	// HostedNames reports which of names tenantID hosts, so npm audit
	// never forwards them upstream.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)
}

// HostedFileChecker is implemented by a hosted ecosystem whose catalog rows
// can outlive what it serves (a removed, staged or policy-refused file). The
// console download presigns a hosted file only when HostedFileServed says the
// registry reg serves the file rec names now, whatever is still in storage.
type HostedFileChecker interface {
	HostedFileServed(ctx context.Context, reg registries.Registry, rec catalog.Record) (bool, error)
}

// MavenHosted serves the Maven registries of kind hosted — see
// Deps.MavenHosted's doc. ServeFile answers a GET or HEAD of the repository
// path (relative to the registry, validated as a path but not yet as a layout
// path) for the resolved registry reg, a miss being a 404 and never a
// fall-through to a mirror. HandlePut is the full PUT handler (`mvn deploy`)
// and reads the registry from the request (RegistryFrom). Unlike npm, there is
// no wire-protocol delete; see mavenhosted's RegisterRoutes for the admin-API
// equivalent. The implementation imports this package, so the router reaches
// it through this interface rather than importing it.
type MavenHosted interface {
	ServeFile(c *gin.Context, reg registries.Registry, path string)
	HandlePut(c *gin.Context)
	// ServeUnsupported answers a method the layout does not use (POST, PATCH,
	// DELETE): 405, and the refused attempt is audited.
	ServeUnsupported(c *gin.Context, reg registries.Registry)
}

// NuGetHosted serves the NuGet registries of kind hosted — see
// Deps.NuGetHosted's doc. The Serve methods answer a GET for the resolved
// registry reg, a miss being a 404 and never a fall-through to a mirror;
// publicURL is the registry's own URL
// (RegistryPublicURL), which every URL they generate is built on, and
// semver2 selects the registration hive that includes SemVer 2.0.0 packages.
// HandlePush, HandleDelete (unlist) and HandleRelist are the PUT, DELETE and
// POST handlers (`nuget push`, `nuget delete`) and read the registry from the
// request (RegistryFrom). The implementation imports this package, so the
// router reaches it through this interface rather than importing it.
type NuGetHosted interface {
	ServeServiceIndex(c *gin.Context, reg registries.Registry, publicURL string)
	ServeVersions(c *gin.Context, reg registries.Registry, id string)
	ServePackageFile(c *gin.Context, reg registries.Registry, id, version, filename string)
	ServeRegistrationIndex(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id string)
	ServeRegistrationPage(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id, lower, upper string)
	ServeRegistrationLeaf(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id, version string)
	ServeSearch(c *gin.Context, reg registries.Registry, publicURL string)
	ServeAutocomplete(c *gin.Context, reg registries.Registry)
	HandlePush(c *gin.Context)
	HandleDelete(c *gin.Context)
	HandleRelist(c *gin.Context)
	// ServeUnsupported answers a write method sent to one of the read-only
	// documents: 405, and the refused attempt is audited.
	ServeUnsupported(c *gin.Context, reg registries.Registry)
}

// CargoHosted serves the Cargo registries of kind hosted — see
// Deps.CargoHosted's doc. ServeIndex and ServeDownload answer a GET for the
// resolved registry reg, a miss being a 404 and never a fall-through to the
// index.crates.io mirror. HandlePublish is the full PUT handler (`cargo
// publish`) and reads the registry from the request (RegistryFrom);
// HandleYank/HandleUnyank/HandleOwnersGet/HandleOwnersMutate take the crate
// (and, for yank/unyank, version) already parsed by the caller, since cargo's
// own protocol packs several distinct write actions under one wildcard route
// the same way its GET side does (see cargo.go's cargoHandler doc). The
// implementation imports this package, so the router reaches it through this
// interface rather than importing it.
type CargoHosted interface {
	ServeIndex(c *gin.Context, reg registries.Registry, name string)
	ServeDownload(c *gin.Context, reg registries.Registry, name, version string)
	HandlePublish(c *gin.Context)
	HandleYank(c *gin.Context, crate, version string)
	HandleUnyank(c *gin.Context, crate, version string)
	HandleOwnersGet(c *gin.Context, crate string)
	HandleOwnersMutate(c *gin.Context, crate string)
	HandleSearch(c *gin.Context)
}

// PyPIHosted serves the PyPI registries of kind hosted — see
// Deps.PyPIHosted's doc. ServeSimpleIndex and ServeFile answer a GET for the
// resolved registry reg (name already PEP 503-normalized by the caller), a
// miss being a 404 and never a fall-through to the pypi.org mirror.
// HandleUpload is the full POST handler (`twine upload`) and reads the
// registry from the request (RegistryFrom). Unlike npm, there's no
// wire-protocol delete — see internal/pypihosted's RegisterRoutes for the
// admin-API equivalent. The implementation imports this package, so the
// router reaches it through this interface rather than importing it.
type PyPIHosted interface {
	ServeSimpleRoot(c *gin.Context, reg registries.Registry)
	ServeSimpleIndex(c *gin.Context, reg registries.Registry, normalizedName string)
	ServeFile(c *gin.Context, reg registries.Registry, normalizedName, path string)
	ServeProvenance(c *gin.Context, reg registries.Registry, normalizedName, version, filename string)
	HandleUpload(c *gin.Context)
}

// GoModuleHosted serves the Go registries of kind hosted — see
// Deps.GoModuleHosted's doc. The implementation (internal/gomodhosted)
// imports this package, so the router reaches it through this interface.
// There's no write method: GOPROXY has no public write protocol, so the write
// side is a plain /api/v1 admin route the implementation registers through
// ExtendRoutes. ServeMeta handles "@latest"/"@v/list" (metaPath, matching
// goModHandler's own two literal suffixes); ServeContent handles a specific
// version's "info"/"mod"/"zip" (ext, matching splitGoModFile's three
// extensions; escapedVersion is the version as it appears in the URL). Both
// answer for the resolved registry reg from what was uploaded to it, a miss
// being a 404 and never a fall-through to the proxy.golang.org mirror.
// ServeUnsupported answers a write method sent to a GOPROXY route: 405, and
// the refused attempt is audited.
type GoModuleHosted interface {
	ServeMeta(c *gin.Context, reg registries.Registry, escapedModule, metaPath string)
	ServeContent(c *gin.Context, reg registries.Registry, escapedModule, escapedVersion, ext string)
	ServeUnsupported(c *gin.Context, reg registries.Registry)
}

// TerraformHosted serves the Terraform registries of kind hosted — see
// Deps.TerraformHosted's doc. The implementation (internal/terraformhosted)
// imports this package, so the router reaches it through this interface.
// Each method answers for the resolved registry reg from what was published
// to it, a miss being a 404 and never a fall-through to a mirror. The module
// and provider registry protocols have no public write API, so the write side
// is a plain /api/v1 admin route the implementation registers through
// ExtendRoutes.
//
// The archive methods (ModuleArchive, ProviderArchive, ProviderFile) serve
// the download URLs the registry itself issued. Terraform sends no
// credentials to those URLs, so the signed token in the URL is the
// authentication: the router verifies it and that it was issued for this
// registry, its tenant and the item the URL names, and passes the decoded
// token, which alone says what to serve. ProviderFile serves the SHA256SUMS
// file or its signature, as the token's kind says.
type TerraformHosted interface {
	ModuleVersions(c *gin.Context, reg registries.Registry, namespace, name, system string)
	ModuleDownload(c *gin.Context, reg registries.Registry, namespace, name, system, version string)
	ModuleArchive(c *gin.Context, reg registries.Registry, tok terraform.HostedToken)
	ProviderVersions(c *gin.Context, reg registries.Registry, namespace, typ string)
	ProviderDownload(c *gin.Context, reg registries.Registry, namespace, typ, version, os, arch string)
	ProviderArchive(c *gin.Context, reg registries.Registry, tok terraform.HostedToken)
	ProviderFile(c *gin.Context, reg registries.Registry, tok terraform.HostedToken)
	// ServeUnsupported answers a write method sent to a registry route: 405
	// with Allow, and the refused attempt is audited.
	ServeUnsupported(c *gin.Context, reg registries.Registry)
}

// ComposerHosted serves the Composer registries of kind hosted — see
// Deps.ComposerHosted's doc. The implementation (internal/composerhosted)
// imports this package, so the router reaches it through this interface.
// ServePath answers for the resolved registry reg from what was uploaded to
// it, a miss being a 404 and never a fall-through to a mirror. It fans out
// across packages.json, p2/.../ and files/... (repoRelativePath is the path
// after the registry's slug) rather than exposing three Serve* methods, and
// reports whether repoRelativePath matched a recognized shape at all: false
// means composerHandler writes a generic 404, while ServePath writes its own
// 404 for a recognized shape naming an unknown package or version.
// ServeUnsupported answers a write method sent to a repository route: 405,
// and the refused attempt is audited.
type ComposerHosted interface {
	ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) (served bool)
	ServeUnsupported(c *gin.Context, reg registries.Registry)
	// HostedNames reports which of names ("vendor/name") tenantID hosts in
	// any of its registries, so the advisory API never forwards them.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)
}

// RPMHosted serves the RPM registries of kind hosted — see Deps.RPMHosted's
// doc. rpmHandler dispatches every request for one to ServePath, which
// answers the registry's repodata/ documents (repomd.xml and its signature
// and key, and the checksum-named metadata files) and Packages/ files from
// what was uploaded to it, a miss being a 404 and never a fall-through to a
// mirror. served is false for a path that is none of those, which the caller
// answers with a 404. The implementation (internal/rpmhosted) imports this
// package, so the router reaches it through this interface rather than
// importing it.
type RPMHosted interface {
	ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) (served bool)
}

// AptHosted serves the apt registries of kind hosted — see Deps.AptHosted's
// doc. aptHandler dispatches every request for one to ServePath, which answers
// the registry's dists/ documents (Release, InRelease and Release.gpg, the
// Packages indexes and their by-hash copies), its pool/ files and its key from
// what was uploaded to it, a miss being a 404 and never a fall-through to a
// mirror. served is false for a path that is none of those, which the caller
// answers with a 404. The implementation (internal/apthosted) imports this
// package, so the router reaches it through this interface rather than
// importing it.
type AptHosted interface {
	ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) (served bool)
}

// ApkHosted serves the apk registries of kind hosted — see Deps.ApkHosted's
// doc. apkHandler dispatches every request for one to ServePath, which answers
// from what was uploaded to the registry, a miss being a 404 and never a
// fall-through to a mirror. served is false for a path that is none of those,
// which the caller answers with a 404.
type ApkHosted interface {
	ServePath(c *gin.Context, reg registries.Registry, repoRelativePath string) (served bool)
}

// RubyGemsHosted serves the RubyGems registries of kind hosted — see
// Deps.RubyGemsHosted's doc. ServeVersions, ServeNames, ServeInfo and
// ServeGemFile answer a GET for the resolved registry reg from what was pushed
// to it, a miss being a 404 and never a fall-through to the rubygems.org
// mirror. ServeLegacy answers the Marshal-era routes the registry does not
// serve. HandlePush and HandleYank are `gem push` and `gem yank` (a removal:
// RubyGems has no unyank), HandleOwnersList and HandleOwnersMutate `gem
// owner`, and HandleAPIKey the key requests of `gem signin`; the write
// handlers check the rubygems:publish permission themselves, audit every
// attempt and read the registry from the request (RegistryFrom). Yank params
// arrive form-encoded, possibly in a DELETE body. The implementation
// (internal/rubygemshosted) imports this package, so the router reaches it
// through this interface.
type RubyGemsHosted interface {
	ServeVersions(c *gin.Context, reg registries.Registry)
	ServeNames(c *gin.Context, reg registries.Registry)
	ServeInfo(c *gin.Context, reg registries.Registry, gemName string)
	ServeGemFile(c *gin.Context, reg registries.Registry, filename string)
	ServeLegacy(c *gin.Context, reg registries.Registry)
	HandlePush(c *gin.Context)
	HandleYank(c *gin.Context)
	HandleOwnersList(c *gin.Context, gemName string)
	HandleOwnersMutate(c *gin.Context, gemName string)
	HandleAPIKey(c *gin.Context)
}

// HelmHosted serves the Helm registries of kind hosted: the OCI protocol of a
// registry on its hostname (Serve, as for a hosted Docker registry), and the
// classic chart repository under /helm/<slug>/, where ServeIndex answers
// index.yaml, ServeChart a chart archive or its provenance file, HandleUpload
// the ChartMuseum-style upload (`POST /api/charts`) and HandleDelete its
// DELETE. HandleUpload and HandleDelete read the registry from the request
// (RegistryFrom) and check the helm:publish permission themselves, so a refused
// attempt is audited. The implementation imports this package, so the router
// reaches it through this interface.
type HelmHosted interface {
	OCIHosted
	ServeIndex(c *gin.Context, reg registries.Registry)
	ServeChart(c *gin.Context, reg registries.Registry, name, version string, prov bool)
	HandleUpload(c *gin.Context)
	HandleDelete(c *gin.Context, name, version string)
}

// UpstreamAccessChecker optionally restricts which principal/source IP
// combinations may reach a registry, hosted or mirror, beyond ordinary
// tenant-role gating — see Deps.UpstreamAccess's doc. nil (the OSS
// default) means every request that already passed the tenant check is
// allowed.
type UpstreamAccessChecker interface {
	Allowed(ctx context.Context, upstreamID string, principal auth.Principal, remoteIP net.IP) (bool, error)
}

// Profile is optional display metadata about a signed-in principal —
// GitHub's login/name/avatar_url, or an enterprise SSO connection's
// OIDC/SAML equivalent (see internal/githubauth.Profile,
// enterprise/sso.Profile) — never authoritative for anything but
// meHandler's response. A user provisioned by a token, not a login, has
// none of these on file.
type Profile struct {
	Login     string
	Name      string
	AvatarURL string
}

// ProfileResolver looks up userID's display Profile, if the login
// mechanism it backs provisioned that user at all — see Deps.Profile.
type ProfileResolver interface {
	ResolveProfile(ctx context.Context, userID string) (Profile, bool, error)
}

// ProfileResolvers tries each Resolver in turn, returning the first hit.
// A user is provisioned by exactly one login mechanism, so this is
// "find the one that knows them," not a blend — see cmd/kurra's wiring
// of Deps.Profile, which chains GitHub's resolver with enterprise SSO's.
// A nil entry (the OSS build's SSO resolver) is skipped, not called.
type ProfileResolvers []ProfileResolver

func (rs ProfileResolvers) ResolveProfile(ctx context.Context, userID string) (Profile, bool, error) {
	for _, r := range rs {
		if r == nil {
			continue
		}
		p, ok, err := r.ResolveProfile(ctx, userID)
		if err != nil {
			return Profile{}, false, err
		}
		if ok {
			return p, true, nil
		}
	}
	return Profile{}, false, nil
}

// SettingsInvalidator evicts what was computed from settings that have just
// been written. *invalidation.Hub satisfies it.
type SettingsInvalidator interface {
	// InvalidateTenant is for a write to one tenant's settings.
	InvalidateTenant(tenantID string)
	// InvalidateAll is for a write to an organization's settings, which every
	// tenant of the organization inherits.
	InvalidateAll()
}

// RegistryUpstreamInvalidator evicts what was cached through a mirror
// registry's upstream after that upstream changed.
type RegistryUpstreamInvalidator interface {
	InvalidateRegistryUpstream(tenantID, registryID string)
}

// Deps holds every dependency the API layer routes requests to.
//
// Each field carries a wire tag. A "required" field is one app.Run always sets
// to a value that is not nil; the server refuses to start when one is unset.
// NewRouter itself tolerates a nil one, so tests can build a partial Deps. An
// "optional" field is one where nil is a supported configuration, or whose type
// has no nil (a number, a string) or may be legitimately empty (a slice).
type Deps struct {
	// UpstreamHTTPClient is the *http.Client every internal/registry/*
	// adapter should fetch through — registry.NewUpstreamHTTPClient(),
	// shared process-wide, tuned above net/http's stock
	// MaxIdleConnsPerHost=2. Routes build an adapter per request — the
	// mirrors, internal/api/oci.go, apt.go, and npm.go's tenant-custom-upstream
	// branch, because the upstream is the tenant's own, resolved at request
	// time — and read this field to do the same. A test Deps that doesn't
	// exercise one of those may leave it nil; each such call site then falls
	// back to http.DefaultClient.
	UpstreamHTTPClient *http.Client    `wire:"required"`
	Gateway            *cache.Gateway  `wire:"required"`
	Tokens             auth.TokenStore `wire:"required"`
	// ServicePrincipals backs the service principals admin API. Without it
	// those routes answer 501 (tests only).
	ServicePrincipals auth.ServicePrincipalStore `wire:"required"`
	Tenancy           tenancy.Store              `wire:"required"`
	Org               org.Store                  `wire:"required"`
	// UpstreamCredentials is the named, encrypted credential object
	// mirror registries reference (internal/upstreamcred).
	UpstreamCredentials upstreamcred.Store `wire:"required"`
	// Registries backs the registries admin API (internal/registries).
	// Without it those routes cannot serve (tests only).
	Registries registries.Store `wire:"required"`
	// RegistryInvalidator is told about every registry the admin API
	// changes, so the request-resolution cache (registries.Resolver) never
	// serves a stale row. A test with no resolver cache may leave it nil.
	RegistryInvalidator registries.Invalidator `wire:"required"`
	// RegistryUpstreamInvalidator is told when a mirror's upstream URL or
	// credential changes, so every instance drops what it cached from the
	// old upstream. *invalidation.Hub satisfies it. Without it only this
	// instance's metadata documents are dropped.
	RegistryUpstreamInvalidator RegistryUpstreamInvalidator `wire:"required"`
	// RegistryHostnames keeps the hosts of hostname-addressed registries:
	// the hostname on create and update, and the challenge and release routes. The same
	// store as Registries.
	RegistryHostnames registries.HostnameStore `wire:"required"`
	// RegistryHostnameVerify is how a hostname outside RegistryBaseDomain is
	// proven (KURRA_REGISTRY_HOSTNAME_VERIFY): "cname" or "off".
	RegistryHostnameVerify string `wire:"optional"`
	// RegistryHostnameVerifier checks the proof when that is "cname". Nil
	// when it is "off".
	RegistryHostnameVerifier registries.HostnameClaimVerifier `wire:"optional"`
	// Reservations backs the per-registry name reservation routes
	// (internal/reservations).
	Reservations reservations.Store `wire:"required"`
	// EverHosted backs the ever-hosted name routes: the tenant's record of
	// every name published to a hosted registry.
	EverHosted reservations.EverHostedStore `wire:"required"`
	// EverHostedPurgeCheck says whether every version of a name has been
	// purged, which lets an ever-hosted name be released without an
	// explicit confirmation. Each ecosystem registers its own checker in a
	// reservations.PurgeCheckers; a test that leaves it nil always needs the
	// confirmation.
	EverHostedPurgeCheck reservations.PurgeChecker `wire:"required"`
	// ShadowOverrides backs the per-name guardrail overrides.
	ShadowOverrides reservations.OverrideStore `wire:"required"`
	// Guardrail checks a new exact-name reservation against the names the
	// tenant's mirrors serve (reservations.Guardrail). A test that leaves it
	// nil skips the check; a server must never run that way.
	Guardrail ReservationGuardrail `wire:"required"`
	// HostedNameFinders refuse a reservation that covers a name another
	// hosted registry already holds: of the tenant, or of the organization
	// for an organization-wide reservation (reservations.HostedNameFinders).
	// A test that leaves it nil skips the check; a server must never run that
	// way.
	HostedNameFinders HostedNameFinder `wire:"required"`
	// SettingsInvalidator is told when a tenant's or an organization's settings
	// are written, so what was computed from them (effective settings, block
	// decisions) is dropped at once, on every instance, rather than when it
	// expires. A test with nothing cached may leave it nil.
	SettingsInvalidator SettingsInvalidator `wire:"required"`
	// DenyInvalidator is told about reservation and ever-hosted changes so
	// cached mirror deny decisions are dropped at once. A test with nothing
	// cached may leave it nil.
	DenyInvalidator reservations.Invalidator `wire:"required"`
	// MirrorDenier decides which names a mirror registry must refuse
	// (reserved by a hosted registry or ever hosted in the tenant). The
	// mirrors of most ecosystems, Maven included, consult it before any cache
	// or upstream access. A test that leaves it nil disables the check; a
	// server must never run that way.
	MirrorDenier MirrorDenier `wire:"required"`
	// NpmMaxMetadataBytes caps an npm mirror's buffered upstream metadata
	// body; zero means registry.DefaultMaxMetadataBytes.
	NpmMaxMetadataBytes int64 `wire:"optional"`
	// MavenMaxMetadataBytes is the same cap for a Maven mirror's
	// maven-metadata.xml and its checksums.
	MavenMaxMetadataBytes int64 `wire:"optional"`
	// OAuthCodes records redeemed Terraform login authorization codes,
	// shared across replicas. A test may leave it nil, which falls back to a
	// per-process set.
	OAuthCodes oauthcode.Store `wire:"required"`
	// SigningKeys backs the public signing keys registered on hosted
	// registries (internal/signingkeys).
	SigningKeys signingkeys.Store `wire:"required"`
	// OCILineage remembers which manifests a verified image index lists, so
	// they inherit its verification. Without it each manifest stands alone
	// (tests only).
	OCILineage ociregistry.Lineage `wire:"required"`
	// Tombstones backs the tombstone listing of a registry.
	Tombstones tombstones.Store `wire:"required"`
	// RegistryContent resolves the blob store holding a tenant's registry
	// content, for purging a removed registry. A store without
	// storage.PrefixStore makes purge fail with 501, as does nil (tests only).
	RegistryContent func(ctx context.Context, tenantID string) (storage.Store, error) `wire:"required"`
	// RegistryPurgeHooks delete the per-ecosystem rows of a purged registry
	// (registries.Purger.Hooks).
	RegistryPurgeHooks []registries.PurgeHook `wire:"optional"`
	// TenantPurgeStart asks for the job that finishes tenant purges to run
	// now. A failure, or nil in a test, leaves it to the job's scheduled run.
	TenantPurgeStart func(ctx context.Context) error `wire:"required"`
	// TenantRestoreHooks clean up grants an edition keeps outside the core
	// schema after a tenant is restored (enterprise trust policies, SSO
	// mapping rules). Empty on OSS. Run after the restore commits.
	TenantRestoreHooks []tenancy.TenantRestoreHook `wire:"optional"`
	// RegistryResolver maps a request's path slug to a registry for the
	// path-addressed ecosystem routes (npm). Without it those routes are
	// unregistered (tests only).
	RegistryResolver *registries.Resolver `wire:"required"`
	// TrustedProxies are the proxies (IPs or CIDRs) whose X-Forwarded-For is
	// believed when working out a client's address. Empty trusts none, so
	// the client is the connection's own peer.
	TrustedProxies []string `wire:"optional"`
	// BaseURL is this instance's public base URL (KURRA_BASE_URL), used
	// to build the registry URLs written into generated metadata. Empty
	// (tests only) falls back to the request's own scheme and host.
	BaseURL string      `wire:"optional"`
	Usage   usage.Store `wire:"required"`

	// Catalog backs artifact search/inspect (internal/api/artifacts.go).
	// A test that leaves it nil gets an empty result/404 from the endpoints
	// rather than a 500.
	Catalog catalog.Reader `wire:"required"`

	// OCIImages backs the OCI-specific tag/manifest-structure bookkeeping
	// internal/api/oci.go records at its three manifest touch points (a
	// tag-addressed pull, a digest-addressed pull, and a push) and
	// internal/api/oci_images.go reads back — see internal/ociimage's
	// package doc for why this is separate from Catalog. A test that leaves
	// it nil skips recording and gets an empty result from the oci-images
	// endpoints, as with Catalog above.
	OCIImages ociimage.Store `wire:"required"`
	// OCIBuildInfo records the build annotations and provenance of images
	// pulled through a Docker mirror. A test that leaves it nil records none.
	OCIBuildInfo ocibuild.Store `wire:"required"`
	// OCIBuildJobs enqueues the reads of build provenance. A test that
	// leaves it nil records rows that are never read.
	OCIBuildJobs ocibuild.JobEnqueuer `wire:"required"`
	// OCIHostedImages backs the same endpoints for an image or chart
	// published to a hosted registry, which keeps its own tags and manifests.
	// A test that leaves it nil gets empty answers.
	OCIHostedImages ociimage.HostedSource `wire:"required"`

	// Advisory backs the shared, non-tenant-scoped npm advisory cache in
	// front of proxyNpmSecurity's advisories/bulk and audits/quick
	// handling (internal/api/npm.go) — see internal/advisory's package
	// doc. A test that leaves it nil live-proxies every npm audit call
	// uncached. Even when non-nil, it's only ever consulted for a mirror
	// of the public npm registry — a mirror of any other upstream always
	// takes the uncached live-proxy path, since a private upstream's
	// advisory data isn't safe to fold into this shared cache. See
	// proxyNpmSecurity's doc.
	Advisory *advisory.Resolver `wire:"required"`

	// OSV backs the generic, ecosystem-agnostic vulnerability check in
	// vulnerabilitiesForDetail for every ecosystem npm's own separate
	// Advisory system doesn't cover — see internal/osv's package doc
	// and vulnerabilitiesForDetail's own doc for exactly which
	// ecosystems that is today. A test that leaves it nil makes every one
	// of those ecosystems report not_available. Even non-nil, a given
	// ecosystem still reports not_checked until its own OSV sync has
	// completed at least once (GetSyncState) — the sync can be switched
	// off (KURRA_OSV_SYNC_ENABLED) or still be bootstrapping, and this is
	// what keeps an empty Store from silently reading as a fabricated
	// "no known advisories."
	OSV osv.Store `wire:"required"`

	// EPSS backs the exploit-likelihood fields next to advisories. A test
	// that leaves it nil gets none of them, and a lookup that fails omits
	// them as well: the fields are display-only and never fail a read.
	EPSS epss.Store `wire:"required"`

	// KEV backs the known-exploited fields next to advisories, from CISA's
	// catalogue. It is the read side only. A test that leaves it nil gets none
	// of them, and a lookup that fails omits them as well: the fields are
	// display-only and never fail a read.
	KEV kev.Reader `wire:"required"`

	// TerraformAttestations backs the Terraform-specific signature
	// verification result artifacts.go's lookupArtifactHandler reads back
	// into artifactDetail.Attestations — see
	// internal/registry/terraform's package doc for where the write side
	// (registry/terraform.Adapter.Fetch) records it. A test that leaves it
	// nil always gets notAvailableAttestations.
	TerraformAttestations terraform.AttestationReader `wire:"required"`

	// TerraformAttestationRecorder is the write side: the Terraform mirror
	// handlers hand it to the adapter they build per registry, which records
	// each provider archive whose signature it verified. A test that leaves
	// it nil records nothing; the archive is still verified.
	TerraformAttestationRecorder terraform.AttestationRecorder `wire:"required"`

	// Provenance backs SLSA/in-toto build-provenance verification status
	// for a self-produced artifact — artifacts.go's lookupArtifactHandler
	// reads it back into artifactDetail.Attestations, tried before
	// TerraformAttestations (see attestationsForDetail). nil until
	// cmd/kurra wires enterprise/provenance's Postgres-backed store, in
	// which case Attestations falls through to TerraformAttestations (or
	// notAvailableAttestations if that's nil too), same
	// degrade-gracefully posture as TerraformAttestations itself. See
	// the SLSA attestation design.
	Provenance ProvenanceReader `wire:"optional"`

	// ImageAdvisories lists the container images whose packages have
	// advisories on the security advisories list; nil lists none.
	ImageAdvisories ImageAdvisorySource `wire:"optional"`

	// SSOGrants marks the members a single sign-on connection's rules
	// granted on the member list; nil marks none.
	SSOGrants SSOGrantSource `wire:"optional"`

	// SSOAccess reports whether single sign-on's rules decide an
	// organization's tenant access; while they do, the organization routes
	// refuse to grant tenant access by hand. nil never refuses.
	SSOAccess SSOTenantAccess `wire:"optional"`

	// Blocklist optionally reports an artifact's current manual
	// governance status (denylist/isolate) on the detail response — see
	// cache.BlocklistChecker's doc. nil (the OSS default) means every
	// artifact reports "allow": the same Gateway.Blocklist instance
	// cmd/kurra wires into the fetch path, reused here for read-only
	// status display rather than a second enterprise-specific interface.
	Blocklist cache.BlocklistChecker `wire:"optional"`

	// HelmHosted serves the Helm registries of kind hosted, on their
	// hostname and under /helm/<slug>/. cmd/kurra always sets it; when nil
	// (router tests that don't exercise hosted registries) a hosted
	// registry answers 404.
	HelmHosted HelmHosted `wire:"required"`

	// NpmHosted serves the npm registries of kind hosted under /npm/<slug>/.
	// cmd/kurra always sets it; when nil (router tests that don't exercise
	// hosted registries) a hosted registry answers 404.
	NpmHosted NpmHosted `wire:"required"`

	// MavenHosted serves the Maven registries of kind hosted under
	// /maven/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404 on
	// reads and 405 on writes.
	MavenHosted MavenHosted `wire:"required"`

	// NuGetHosted serves the NuGet registries of kind hosted under
	// /nuget/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404.
	NuGetHosted NuGetHosted `wire:"required"`

	// CargoHosted serves the Cargo registries of kind hosted under
	// /cargo/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404 on
	// reads and 405 on writes.
	CargoHosted CargoHosted `wire:"required"`

	// PyPIHosted serves the PyPI registries of kind hosted under
	// /pypi/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404 on
	// reads and 405 on upload.
	PyPIHosted PyPIHosted `wire:"required"`

	// GoModuleHosted serves the Go registries of kind hosted under
	// /go/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404.
	GoModuleHosted GoModuleHosted `wire:"required"`

	// TerraformHosted serves the Terraform registries of kind hosted on
	// their registry hostnames (NewTerraformHostHandler). cmd/kurra always
	// sets it; when nil (tests that don't exercise hosted registries) a
	// hosted registry answers 404.
	TerraformHosted TerraformHosted `wire:"required"`

	// OCIHosted serves the Docker registries of kind hosted on their
	// registry hostnames (NewOCIHostHandler). cmd/kurra always sets it; when
	// nil (tests that don't exercise hosted registries) a hosted registry
	// answers 404.
	OCIHosted OCIHosted `wire:"required"`

	// ComposerHosted serves the Composer registries of kind hosted under
	// /composer/<slug>/. cmd/kurra always sets it; when nil (router tests
	// that don't exercise hosted registries) a hosted registry answers 404.
	ComposerHosted ComposerHosted `wire:"required"`

	// RubyGemsHosted serves the RubyGems registries of kind hosted under
	// /rubygems/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404 on reads
	// and 405 on writes.
	RubyGemsHosted RubyGemsHosted `wire:"required"`

	// RubyGemsVersions remembers each RubyGems mirror's `versions` document
	// for a short time, so serving a cached gem can check it against upstream
	// yanks without a request to the upstream each time. A test that leaves
	// it nil checks the upstream on every cached download.
	RubyGemsVersions *RubyGemsVersionsCache `wire:"required"`

	// RPMHosted serves the RPM registries of kind hosted under
	// /rpm/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404.
	RPMHosted RPMHosted `wire:"required"`

	// AptHosted serves the apt registries of kind hosted under
	// /apt/<slug>/. cmd/kurra always sets it; when nil (router tests that
	// don't exercise hosted registries) a hosted registry answers 404.
	AptHosted AptHosted `wire:"required"`

	// ApkHosted serves the apk registries of kind hosted under
	// /apk/<slug>/. app.Run always sets it; when nil (tests that don't
	// exercise hosted registries) a hosted registry answers 404.
	ApkHosted ApkHosted `wire:"required"`

	// HomebrewMap is the deployment-wide bottle digest map homebrew mirrors
	// serve from (/homebrew/<slug>/), with the indexes each registry was
	// served. app.Run always sets it; when nil no homebrew route is
	// registered.
	HomebrewMap homebrewpackage.Served `wire:"required"`

	// HomebrewMetadata configures the unauthenticated /homebrew/api/ route
	// serving Homebrew's signed metadata files. nil (KURRA_HOMEBREW_METADATA_ENABLED
	// false) leaves it unregistered.
	HomebrewMetadata *HomebrewMetadataOptions `wire:"optional"`

	// GitHubAuth optionally serves "Sign in with GitHub" — kurra's
	// OSS-baseline human login (see internal/githubauth's package doc),
	// compiled into every build but only wired up when
	// KURRA_GITHUB_CLIENT_ID/KURRA_GITHUB_CLIENT_SECRET are set (new accounts
	// then join only by invite or a KURRA_GITHUB_JOIN_* rule; see
	// internal/app/github_auth.go). nil (the default,
	// e.g. an unconfigured deployment) means the /oauth/github/* routes
	// below aren't registered at all. Unlike HelmHosted/NpmPublish
	// above, this isn't an enterprise-only capability — it's core OSS
	// behavior that just happens to be off until configured.
	GitHubAuth *githubauth.Handler `wire:"optional"`
	// SignInProviders are sign-in methods an edition offers beside GitHub
	// (GET /oauth/providers).
	SignInProviders []SignInProvider `wire:"optional"`
	// GitHubUsers resolves an invited GitHub login to the numeric id the
	// invite is bound to. nil uses GitHubAuth; with neither, invites cannot
	// be created.
	GitHubUsers GitHubUserResolver `wire:"optional"`

	// Sessions backs the browser-cookie half of withAdminAuth (see
	// internal/session). A test that leaves it nil gets an admin API that
	// accepts bearer tokens only, and /oauth/logout isn't registered at all.
	// Independent of GitHubAuth, since any login flow (GitHub today, an
	// enterprise SSO callback later) creates sessions through the same Store.
	Sessions session.Store `wire:"required"`

	// SessionMaxLifetime/SessionIdleTimeout are the deployment's
	// configured session lifetime defaults (config.Config's own fields
	// of the same name) — createTenantSessionHandler needs these to
	// mint a switched-to session the same way githubauth.Handler.signIn
	// does, since it isn't itself a githubauth.Handler method. Zero
	// value only if Sessions is also nil (switching is unreachable
	// without a session store anyway).
	SessionMaxLifetime time.Duration `wire:"optional"`
	SessionIdleTimeout time.Duration `wire:"optional"`

	// Audit records admin-API security actions — currently just
	// revokeUserSessionsHandler's "log this user out everywhere". A test
	// that leaves it nil just leaves those events unrecorded.
	Audit *audit.Logger `wire:"required"`
	// AuditStore is the durable read side — internal/api/audit_events.go's
	// listAuditEventsHandler. Audit above is the write/log side; both
	// are backed by the same postgres.Store, see app.Run.
	AuditStore audit.Store `wire:"required"`

	// DevLoginRoutes optionally mounts the dev-only login and persona
	// switcher routes (/oauth/devlogin/*) for local Playwright e2e runs
	// and role switching in the web UI — see internal/devlogin's package
	// doc. nil (the default) means those routes aren't registered at all,
	// exactly as if they never existed. Deliberately a plain func rather
	// than a *devlogin.Handler: this package must never import
	// internal/devlogin, or the static credential it hardcodes would be
	// linked into every build that imports this one — i.e. every build,
	// period — instead of only a binary built with `-tags devlogin` (see
	// internal/app/devlogin_enabled.go/devlogin_disabled.go).
	DevLoginRoutes func(gin.IRoutes) `wire:"optional"`

	// Buckets is the admin-CRUD store for tenant-owned S3 buckets —
	// distinct from cache.Gateway.Buckets, the request-path resolver
	// built on top of it. See internal/bucket.
	Buckets bucket.Store `wire:"required"`
	// BucketCache is the request path's cache of bucket configs, dropped
	// for a tenant when its bucket is set or deleted. Without it (tests
	// only) changes apply once the cache expires.
	BucketCache interface{ Invalidate(tenantID string) } `wire:"required"`
	// BucketTester backs the admin console's "Test connection" action
	// (internal/api/bucket.go's bucketTestConnectionHandler) — a real
	// connectivity round trip against the tenant's already-saved bucket
	// config, never a client-supplied one — and the check that changed
	// connection settings still reach the same bucket. Without it (tests
	// only) the test route reports not_found. See internal/bucket.Tester's
	// doc.
	BucketTester bucket.Tester `wire:"required"`
	// TenantContent reports whether a tenant has anything in storage, which
	// freezes its bucket: the name can't change and the config can't be
	// deleted. In a test, nil is treated as "has content", the safe answer.
	TenantContent catalog.ContentChecker `wire:"required"`
	// MirrorCache answers whether a mirror has cached content and forgets it
	// when the cache is purged. In a test, nil is treated as "has content",
	// the safe answer for an upstream change, and makes the cache purge a 501.
	MirrorCache MirrorCache `wire:"required"`
	// MirrorUpstreamChanged, when set, is called before a mirror's upstream
	// URL or upstream credential is changed, so state learned from the old
	// upstream (first-seen times) is dropped. An error stops the change. Other
	// replicas keep what they remember until it expires.
	MirrorUpstreamChanged func(ctx context.Context, r registries.Registry) error `wire:"optional"`
	// AWSAssumerRoleARN is kurra's own IAM role ARN, templated into
	// PUT .../bucket's trust-policy response — see internal/api/bucket.go.
	AWSAssumerRoleARN string `wire:"optional"`
	// GCPServiceAccount is kurra's own Google service account email, named
	// in the setup commands for a gcp_service_account bucket.
	GCPServiceAccount string `wire:"optional"`
	// PresignTTL bounds a presigned download URL's lifetime.
	PresignTTL time.Duration `wire:"optional"`
	// RedirectMinBytes is the smallest object a registry in redirect
	// delivery mode sends to storage; smaller objects stream.
	RedirectMinBytes int64 `wire:"optional"`
	// WriteIdleTimeout is how long a write of a streamed body may wait on a
	// client that stopped reading before the connection is cut; zero uses
	// DefaultWriteIdleTimeout. See StreamTransfers.
	WriteIdleTimeout time.Duration `wire:"optional"`
	// BodyIdleTimeout is how long a request body may go without sending a
	// byte before its read fails (KURRA_HTTP_BODY_IDLE_TIMEOUT); zero means
	// DefaultBodyIdleTimeout. BodyMinRate is the slowest a body may arrive,
	// in bytes per second (KURRA_HTTP_BODY_MIN_RATE); zero sets no floor.
	// See bodyReadDeadline.
	BodyIdleTimeout time.Duration `wire:"optional"`
	BodyMinRate     int64         `wire:"optional"`
	// AllowHTTPPublicEndpoint permits a plain-http bucket public_endpoint
	// (dev and test stacks only).
	AllowHTTPPublicEndpoint bool `wire:"optional"`
	// RegistryBaseDomain is the domain hostname-addressed registries live
	// under. A bucket's public endpoint may not be on it, or on BaseURL's
	// host: clients forward their kurra credentials to those hosts.
	RegistryBaseDomain string `wire:"optional"`

	// RateLimitTokens/RateLimitConcurrency back TenantRateLimit — shared
	// across every request, not per-route state, so they're built once in
	// app.Run like every other store here. Per-tenant policy (rps/burst/
	// concurrency) comes from Gateway.Settings (tenancy.EffectiveSettings);
	// RateLimitDefault* are only the fallback for a tenant with no
	// override configured — see the architecture doc.
	RateLimitTokens             ratelimit.Limiter     `wire:"required"`
	RateLimitConcurrency        ratelimit.Concurrency `wire:"required"`
	RateLimitDefaultRPS         float64               `wire:"optional"`
	RateLimitDefaultBurst       int                   `wire:"optional"`
	RateLimitDefaultConcurrency int                   `wire:"optional"`
	// RateLimitTokensDistributed/RateLimitConcurrencyDistributed are the
	// Valkey-backed alternative to RateLimitTokens/RateLimitConcurrency
	// above — non-nil only when enterprise + KURRA_VALKEY_ADDR is
	// configured. checkTenantRateLimit picks between the two per request
	// via entitlement.FeatureDistributedRuntime, since a single process
	// serves organizations on both sides of that license — see its doc.
	RateLimitTokensDistributed      ratelimit.Limiter     `wire:"optional"`
	RateLimitConcurrencyDistributed ratelimit.Concurrency `wire:"optional"`
	// RateLimitPrincipals shares each tenant's limits between its
	// principals, whichever backend counts them. One per process; nil leaves
	// them unshared.
	RateLimitPrincipals *PrincipalLimits `wire:"required"`
	// RateLimitRejections counts requests checkTenantRateLimit rejected —
	// see its doc. Built once in cmd/kurra alongside RateLimitTokens/
	// RateLimitConcurrency; a real no-op (never nil) when metrics are
	// disabled, same posture as TracerProvider/MeterProvider below.
	RateLimitRejections metric.Int64Counter `wire:"required"`

	// TracerProvider/MeterProvider back TracingMiddleware and every other
	// package's own instrumentation (internal/cache.WithObservability,
	// internal/storage.NewInstrumentedStore, ...) — see
	// internal/observability.Setup. Never nil: cmd/kurra always passes
	// Providers's fields, genuine no-ops when tracing/metrics are
	// disabled.
	TracerProvider trace.TracerProvider `wire:"required"`
	MeterProvider  metric.MeterProvider `wire:"required"`

	// Readiness backs GET /readyz. Never nil in a running server: app.Run
	// always wires it. A nil value answers /readyz with 503, so a Deps built
	// without one is reported unready rather than ready.
	Readiness ReadinessChecker `wire:"required"`

	// UpstreamAccess optionally restricts which principal/source IP
	// combinations may reach a tenant-configured upstream — see
	// UpstreamAccessChecker's doc. nil (the OSS default) applies no
	// restriction beyond ordinary tenant-role gating.
	UpstreamAccess UpstreamAccessChecker `wire:"optional"`

	// Entitlement resolves what a deployment is actually licensed for —
	// see internal/entitlement. Never nil: app.Run always wires at least
	// entitlement.Static{} (the OSS default, which never overrides
	// anything). A real, license-key-checked Checker is an enterprise-only
	// capability.
	Entitlement entitlement.Checker `wire:"required"`

	// Ceilings are the limits an organization runs under when its license
	// offers none; the zero value is unlimited.
	Ceilings entitlement.Ceilings `wire:"optional"`

	// Edition is what this build is: EditionOSS, EditionEnterprise or
	// EditionSaaS, reported on the entitlements response. Empty means OSS.
	Edition string `wire:"optional"`

	// RequireDockerHubCredential refuses (422) to create a Docker Hub mirror
	// that references no upstream credential, or to change one's upstream or
	// credential so that it references none, and leaves the default Docker Hub
	// mirror out of a new tenant's defaults. Existing ones keep working, on
	// the shared anonymous limit, and other changes to them are accepted.
	RequireDockerHubCredential bool `wire:"optional"`

	// Jobs backs the background job routes. In a test, nil answers them
	// with 501.
	Jobs JobAdmin `wire:"required"`

	// BlockedArtifacts lists artifacts a gate refused. In a test, nil lists
	// nothing.
	BlockedArtifacts blockindex.Store `wire:"required"`
	// BlockRechecker re-evaluates one blocked artifact on request. nil
	// answers a re-check with 501.
	BlockRechecker blockindex.Rechecker `wire:"optional"`

	// OrgMemberships backs the organization membership routes, which a test
	// that leaves it nil does not get. Org-scoped permissions are resolved
	// from the memberships by PermissionResolver (WithOrgMemberships), not
	// here.
	OrgMemberships orgaccess.Store `wire:"required"`

	// Profile optionally resolves a signed-in principal's display
	// metadata (avatar, name, login handle) for meHandler — see
	// ProfileResolver's doc. nil means meResponse just omits those
	// fields, same as a resolver that found nothing.
	Profile ProfileResolver `wire:"optional"`

	// SSOProfile resolves a user's SSO identity, if any. A user who has one
	// never matches a user of another organization by email: the IdP that
	// asserted it belongs to the organization's owner. nil means no SSO.
	SSOProfile ProfileResolver `wire:"optional"`

	// PermissionResolver resolves a principal's role to its permission
	// set at token-verification time — see PermissionResolver's doc. nil
	// (no resolver wired —
	// shouldn't happen outside a test that never exercises an
	// RBAC-gated route) means every RequirePermission/
	// RequireAdminPermission check on a route reached through this Deps
	// denies unconditionally — see HasPermission's doc; internal/rbac/
	// rbactest is the fixture tests should wire instead. cmd/kurra wires
	// a real, Postgres-backed one.
	PermissionResolver *PermissionResolver `wire:"required"`

	// RBAC resolves role names against the roles table — used by
	// putTenantUserRoleHandler (and, via the exported
	// ValidateRoleName, enterprise/sso's createConnectionHandler) to
	// validate a `role`/`default_role` request field the same way
	// PermissionResolver resolves one for enforcement, while the wire
	// contract keeps taking a role name rather than a role_id. Mandatory —
	// nil denies every role name rather than falling back to a hardcoded
	// list; see
	// ValidateRoleName's doc. cmd/kurra wires a real, Postgres-backed one;
	// a test exercising any of the above must wire internal/rbac/rbactest's
	// fixture.
	RBAC rbac.Store `wire:"required"`

	// WebUI, if non-nil, is the built web console (web/embed.go),
	// served at /dashboard/* by registerSPARoutes. cmd/kurra always sets it;
	// nil registers no console routes. Rooted at the build's contents, not
	// "dist-app" itself: the caller fs.Sub's that off first.
	WebUI fs.FS `wire:"optional"`

	// ExtendRoutes, if non-nil, lets a build register additional routes
	// after core setup — e.g. the hosted-Helm-registry admin CRUD
	// endpoints, whose handlers need a full gin.RouterGroup (shared
	// middleware chain), not just a nil-checked Deps field the way
	// NpmPublish's PUT/DELETE are. nil registers nothing.
	ExtendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps Deps) `wire:"optional"`
}

// init sets gin's release mode as soon as this package loads, not just
// once NewRouter has run — gin.New() is also called per-request by
// oci.go's ociEngine, and defaults to noisy debug-mode output otherwise
// (gin's own init() runs before Go's -test flags are registered, so it
// can't detect "go test" and default to its own test mode the way it
// does outside of package init order).
func init() {
	gin.SetMode(gin.ReleaseMode)
}

// NewRouter builds the top-level HTTP handler for the kurra API.
func NewRouter(deps Deps) http.Handler {
	engine := newEngine(deps)
	engine.HandleMethodNotAllowed = true
	// TracingMiddleware outermost of all — the span should encompass the
	// whole request, including whatever gin.Recovery() has to step in for,
	// same reasoning that already puts RequestLogger ahead of Recovery.
	// TraceIDHeader must run after TracingMiddleware (a span must already
	// exist in context) and before RequestLogger/Recovery (the header has
	// to be queued before any handler starts writing a body) — gin's
	// c.Next() cascade makes both hold given this order.
	engine.Use(SecurityHeaders(httpsBase(deps)))
	engine.Use(TracingMiddleware(deps.TracerProvider, deps.MeterProvider), TraceIDHeader(), RequestLogger(), StreamTransfers(deps), AbortConnection(), gin.Recovery(), bodyReadDeadline(deps), WithUpstreamAccess(deps.UpstreamAccess), WithHostedReadGate(deps.Gateway), WithAuditLogger(deps.Audit))

	engine.GET("/healthz", handleHealth)
	engine.GET("/readyz", handleReadyz(deps.Readiness))

	// The web console, see Deps.WebUI's doc. No-op when nil.
	registerSPARoutes(engine, deps.WebUI)
	// Old /dashboard-new/ addresses keep working. Remove with legacy_dashboard_redirect.go.
	registerLegacyDashboardRedirect(engine)

	// Redoc over the spec generated by `make openapi-gen` — see
	// docs/openapi and the architecture doc. Unauthenticated: it documents
	// shapes and paths, not tenant data. Three plain routes rather than a
	// UI-library wildcard handler: docs/openapi embeds exactly the spec,
	// the Redoc bundle, and the page that wires them together, so there's
	// nothing left for a router to dispatch across.
	docsCSP := pageCSP(openapi.IndexHTML)
	engine.GET("/docs", func(c *gin.Context) {
		c.Header("Content-Security-Policy", docsCSP)
		c.Data(http.StatusOK, "text/html; charset=utf-8", openapi.IndexHTML)
	})
	engine.GET("/docs/openapi.json", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/json", openapi.SwaggerJSON)
	})
	engine.GET("/docs/redoc.standalone.js", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/javascript", openapi.RedocJS)
	})

	// Ecosystem routes — each ecosystem owns its own auth wrapper (see
	// auth_middleware.go), scoped to the scheme its real tooling sends.
	// Grouped by path prefix where an ecosystem has more than one route;
	// a single-route ecosystem (npm, go, cargo, maven) stays a direct
	// registration — a group of one buys nothing.
	registerNpmRoutes(engine, deps)

	registerPyPIRoutes(engine, deps)

	// NuGet — registry-addressed under /nuget/<slug>/; see
	// registerNuGetRoutes.
	registerNuGetRoutes(engine, deps)

	// Helm — the classic chart repository of a registry, under /helm/<slug>/;
	// see registerHelmRoutes.
	registerHelmRoutes(engine, deps)

	// RubyGems — registry-addressed under /rubygems/<slug>/; see
	// registerRubyGemsRoutes.
	registerRubyGemsRoutes(engine, deps)

	// Go modules — registry-addressed under /go/<slug>/; see
	// registerGoRoutes.
	registerGoRoutes(engine, deps)

	// Cargo (Rust) — registry-addressed under /cargo/<slug>/; see
	// registerCargoRoutes.
	registerCargoRoutes(engine, deps)

	// Maven — registry-addressed under /maven/<slug>/; see
	// registerMavenRoutes.
	registerMavenRoutes(engine, deps)

	// apt — see apt.go's aptHandler doc. Unlike docker/helm below, apt's
	// sources.list URI has no forced-addressing constraint, so a tenant's
	// registries (and, until they are replaced, its configured upstreams)
	// are dispatched by a path segment on this engine — {slug} — rather
	// than by Host. One wildcard route, dispatched internally by sub-path,
	// same gin-routing reason cargoHandler's own single route is (see its
	// doc). Reads only: apt has no push protocol.
	aptRoute := []gin.HandlerFunc{withAptAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), aptHandler(deps)}
	engine.GET("/apt/*path", aptRoute...)
	engine.HEAD("/apt/*path", aptRoute...)

	// Composer — registry-addressed under /composer/<slug>/; see
	// registerComposerRoutes.
	registerComposerRoutes(engine, deps)

	// RPM/yum — registry-addressed under /rpm/<slug>/; see
	// registerRPMRoutes.
	registerRPMRoutes(engine, deps)

	// Alpine apk — registry-addressed under /apk/<slug>/; see
	// registerApkRoutes.
	registerApkRoutes(engine, deps)

	// Homebrew bottles — registry-addressed under /homebrew/<slug>/v2/; see
	// registerHomebrewRoutes.
	registerHomebrewRoutes(engine, deps)
	registerHomebrewMetadataRoute(engine, deps)

	// Docker/OCI + Helm OCI are NOT here — see oci_host.go's
	// NewOCIHostHandler doc comment. Real OCI clients only ever address
	// "<host>/v2/..." with no path prefix, so their registries are served
	// by the registry hostname listener, not a route on this engine.

	// Terraform (providers + modules) is served per registry hostname by
	// NewTerraformHostHandler, not on this engine: discovery is fixed at
	// /.well-known/terraform.json of each host, and addresses carry no path.
	// Only the login flow stays here, on the console host.

	// The three routes below implement `terraform login`/`tofu login` —
	// see terraform_oauth.go's package doc. No revoke/logout route: the
	// token this flow issues is an ordinary auth.Token, revoked the same
	// way any other personal token is (DELETE /api/v1/me/tokens/{tokenID}) — a session (which does
	// have its own /oauth/logout below) is only ever what authorized
	// issuing it, never what this flow itself hands back.
	//
	// /authorize is unlike the other two: it's not part of the login.v1
	// spec (kurra's discovery document never advertises it) — it's the
	// JSON action web/src/app/screens/terraform-authorize calls, so it's
	// behind withAdminAuth like any other session-authenticated route,
	// not registered inside oauthGroup's spec-facing pair below it.
	oauthGroup := engine.Group("/oauth/terraform")
	oauthGroup.GET("/authz", terraformAuthzHandler)
	oauthGroup.POST("/authorize", withAdminAuth(deps.Tokens, deps.Sessions, deps.PermissionResolver), terraformAuthorizeHandler(deps))
	oauthGroup.POST("/token", terraformTokenHandler(deps))

	// "Sign in with GitHub" — kurra's OSS-baseline human login, only
	// registered once configured (see Deps.GitHubAuth's doc). Arbitrary
	// non-GitHub IdPs (enterprise/sso, /sso/:connection_id/...) are an
	// enterprise-only capability registered via ExtendRoutes below.
	engine.GET("/oauth/providers", listSignInProvidersHandler(deps))
	if deps.GitHubAuth != nil {
		githubGroup := engine.Group("/oauth/github")
		githubGroup.GET("/login", deps.GitHubAuth.LoginHandler())
		githubGroup.GET("/callback", deps.GitHubAuth.CallbackHandler())
		// The two screens CallbackHandler redirects to instead of
		// signing straight in — see githubauth.ErrOnboardingRequired/
		// ErrSelectOrganizationRequired's docs and
		// github_onboarding.go's package doc.
		githubGroup.GET("/onboarding", githubOnboardingInfoHandler(deps))
		onboardingGuard := onboardingPostGuard(deps)
		githubGroup.POST("/onboarding", onboardingGuard, githubCompleteOnboardingHandler(deps))
		githubGroup.POST("/onboarding/accept-invite", onboardingGuard, githubAcceptInviteHandler(deps))
		githubGroup.GET("/select-organization", githubSelectOrganizationInfoHandler(deps))
		githubGroup.POST("/select-organization", onboardingGuard, githubCompleteSelectOrganizationHandler(deps))
		githubGroup.POST("/select-organization/new-organization", onboardingGuard, githubSelectOrganizationNewOrgHandler(deps))
	}

	// Logout is independent of GitHubAuth — it ends whatever session
	// exists regardless of which login flow created it (GitHub today, an
	// enterprise SSO callback later), so it's only gated on Sessions
	// being configured at all.
	if deps.Sessions != nil {
		engine.POST("/oauth/logout", logoutHandler(deps))
	}

	// Dev-only login and persona switcher — see Deps.DevLoginRoutes's
	// doc. Only ever non-nil in a binary built with `-tags devlogin`.
	if deps.DevLoginRoutes != nil {
		deps.DevLoginRoutes(engine)
	}

	// Admin API — RBAC-checked, bearer token or session cookie (not an
	// ecosystem convention).
	// withAdminAuth/AdminTenantRateLimit are shared at the group level
	// since every admin route uses them; RequireAdminPermission still
	// varies per route (GET vs. mutating verbs need a different
	// permission on the same resource), so it stays a per-route
	// middleware rather than also moving to the group. Both are
	// admin-only variants of withAdminAuth/TenantRateLimit's
	// ecosystem-shared counterparts — see contributing/api.md §4 for
	// why the two can't be the same function: ecosystem adapter routes
	// must never see kurra's own APIError envelope.
	admin := engine.Group("/api/v1", withAdminAuth(deps.Tokens, deps.Sessions, deps.PermissionResolver), registryScopeGuard, AdminTenantRateLimit(deps))

	// The caller's own identity — see meHandler's doc. No
	// RequireAdminPermission: every authenticated principal, any role,
	// needs this to render anything past sign-in.
	admin.GET("/me", meHandler(deps))
	// The delivery capability table — non-sensitive, the same for every
	// tenant, and needed by the console to render the delivery setting.
	admin.GET("/delivery-capabilities", deliveryCapabilitiesHandler())
	// Which ecosystems each control covers — the same for every tenant, and
	// needed by the console beside the settings that name an ecosystem.
	admin.GET("/control-coverage", controlCoverageHandler())
	// The registry base domain and scheme — the same for every tenant, and
	// needed by the console to show a hostname-addressed registry's address
	// before it exists.
	admin.GET("/discovery", discoveryHandler(deps))
	// The full permission catalog — see listPermissionsHandler's doc.
	// Same "no RequireAdminPermission" posture as /me: available to any
	// authenticated principal, any role, any license tier — it's
	// non-sensitive, and
	// the web console needs it even when FeatureCustomRoles isn't
	// licensed, to render the "these are the permissions you could
	// compose — upgrade to build your own roles" upsell panel.
	admin.GET("/permissions", listPermissionsHandler(deps))
	// Reading roles is open at every tier so the console shows the built-in
	// roles; creating custom roles is the enterprise extension's.
	admin.GET("/tenants/:tenant_id/roles", RequireAdminPermission(rbac.PermissionRolesRead), listRolesHandler(deps))
	admin.GET("/tenants/:tenant_id/roles/:role_id", RequireAdminPermission(rbac.PermissionRolesRead), getRoleHandler(deps))
	// The organizations the caller belongs to — see
	// listMyOrganizationsHandler's doc. Same "no RequireAdminPermission"
	// posture as /me/permissions above: it's a member-scoped view of the
	// caller's own memberships, not a privileged listing. For the signed-in
	// person only: a bearer token, whatever it holds, is refused.
	admin.GET("/organizations", requireSession, listMyOrganizationsHandler(deps))
	// Self-service personal tokens/sessions — the web console's Account
	// screen. Minting a personal token needs tokens:self. Listing and
	// revoking one's own tokens is open to a browser session of any role and
	// to a bearer token holding tokens:self (a bearer may always revoke the
	// token it is using). Sessions, invites and activity are for the
	// signed-in person only: a browser session, never a bearer token.
	admin.POST("/me/tokens", RequireAdminPermission(rbac.PermissionTokensSelf), createMyTokenHandler(deps))
	admin.GET("/me/tokens", requireSessionOrPermission(rbac.PermissionTokensSelf), listMyTokensHandler(deps))
	admin.DELETE("/me/tokens/:token_id", requireSessionOrOwnToken(rbac.PermissionTokensSelf), revokeMyTokenHandler(deps))
	if deps.Sessions != nil {
		admin.GET("/me/sessions", requireSession, listMySessionsHandler(deps))
		admin.DELETE("/me/sessions", requireSession, revokeMyOtherSessionsHandler(deps))
		admin.DELETE("/me/sessions/:session_id", requireSession, revokeMySessionHandler(deps))
	}
	// "+ Create organization" from the org/tenant switcher — see
	// createMyOrganizationOnboardingTokenHandler's doc.
	admin.POST("/me/organizations/onboarding-token", createMyOrganizationOnboardingTokenHandler(deps))
	// Invites addressed to the caller's GitHub login — see
	// listMyInvitesHandler's doc. Answering your own invite needs no role,
	// only a browser session.
	admin.GET("/me/invites", requireSession, listMyInvitesHandler(deps))
	admin.POST("/me/invites/:invite_id/accept", acceptMyInviteHandler(deps))
	admin.POST("/me/invites/:invite_id/decline", declineMyInviteHandler(deps))
	// The caller's own recent activity — see listMyActivityHandler's
	// doc. Every role's browser session sees its own activity, regardless
	// of whether it separately holds audit:read.
	admin.GET("/me/activity", requireSession, listMyActivityHandler(deps))

	// Each RequireAdminPermission below names the catalog permission
	// (internal/rbac/catalog.go) that gates this route.
	tenants := admin.Group("/tenants/:tenant_id")
	tenants.POST("/users", RequireAdminPermission(rbac.PermissionUsersWrite), createTenantUserHandler(deps))
	tenants.GET("/users", RequireAdminPermission(rbac.PermissionUsersRead), listTenantUsersHandler(deps))
	tenants.PUT("/users/:user_id/role", RequireAdminPermission(rbac.PermissionUsersWrite), putTenantUserRoleHandler(deps))
	tenants.DELETE("/users/:user_id", RequireAdminPermission(rbac.PermissionUsersWrite), removeTenantUserHandler(deps))
	// Invites — see the GitHub invite design. Same
	// users:write/users:read split as the routes above: creating/
	// revoking an invite is conceptually "creating/removing a user,"
	// listing them is conceptually "reading users."
	tenants.POST("/invites", RequireAdminPermission(rbac.PermissionUsersWrite), createInviteHandler(deps))
	tenants.GET("/invites", RequireAdminPermission(rbac.PermissionUsersRead), listInvitesHandler(deps))
	tenants.DELETE("/invites/:invite_id", RequireAdminPermission(rbac.PermissionUsersWrite), revokeInviteHandler(deps))
	// Force-logout — see revokeUserSessionsHandler's doc. Only meaningful
	// (and only registered) once Sessions is configured; nothing to
	// revoke otherwise.
	if deps.Sessions != nil {
		tenants.DELETE("/users/:user_id/sessions", RequireAdminPermission(rbac.PermissionSessionsRevoke), revokeUserSessionsHandler(deps))
		// Per-session view and revoke, same registration condition.
		tenants.GET("/users/:user_id/sessions", RequireAdminPermission(rbac.PermissionUsersRead), listTenantUserSessionsHandler(deps))
		tenants.DELETE("/users/:user_id/sessions/:session_id", RequireAdminPermission(rbac.PermissionSessionsRevoke), revokeTenantUserSessionHandler(deps))
	}
	tenants.GET("/usage", RequireAdminPermission(rbac.PermissionUsageRead), tenantUsageHandler(deps))

	// Service principals and their tokens — see service_principals.go.
	tenants.POST("/service-principals", RequireAdminPermission(rbac.PermissionServicePrincipalsWrite), createServicePrincipalHandler(deps))
	tenants.GET("/service-principals", RequireAdminPermission(rbac.PermissionServicePrincipalsRead), listServicePrincipalsHandler(deps))
	tenants.GET("/service-principals/:service_principal_id", RequireAdminPermission(rbac.PermissionServicePrincipalsRead), getServicePrincipalHandler(deps))
	tenants.PATCH("/service-principals/:service_principal_id", RequireAdminPermission(rbac.PermissionServicePrincipalsWrite), updateServicePrincipalHandler(deps))
	tenants.DELETE("/service-principals/:service_principal_id", RequireAdminPermission(rbac.PermissionServicePrincipalsWrite), deleteServicePrincipalHandler(deps))
	tenants.POST("/service-principals/:service_principal_id/tokens", requireServicePrincipalMint, createServicePrincipalTokenHandler(deps))
	tenants.GET("/service-principals/:service_principal_id/tokens", RequireAdminPermission(rbac.PermissionServicePrincipalsRead), listServicePrincipalTokensHandler(deps))
	tenants.DELETE("/service-principals/:service_principal_id/tokens/:token_id", RequireAdminPermission(rbac.PermissionServicePrincipalsWrite), revokeServicePrincipalTokenHandler(deps))

	// The tenant's own record (name/slug/organization_id)
	// — distinct from the settings sub-resource below. Deletion is
	// org-scoped, not here — see orgs.DELETE("/tenants/:tenant_id") and
	// deleteOrgTenantHandler's doc.
	tenants.GET("", RequireAdminPermission(rbac.PermissionTenantsRead), getTenantHandler(deps))
	tenants.PUT("", RequireAdminPermission(rbac.PermissionTenantsWrite), updateTenantHandler(deps))
	// The organization's plan as a tenant member sees it, without
	// organization-wide usage.
	tenants.GET("/entitlements", RequireAdminPermission(rbac.PermissionTenantsRead), getTenantEntitlementsHandler(deps))
	tenants.GET("/counts", RequireAdminPermission(rbac.PermissionTenantsRead), getTenantCountsHandler(deps))

	// Tenant switching — re-scopes the caller's own browser session to
	// a sibling tenant of the same organization. No RequireAdminPermission:
	// the email-match check inside the handler is itself the
	// authorization check, same posture as /me. See
	// createTenantSessionHandler's doc for the security boundary.
	if deps.Sessions != nil {
		tenants.POST("/sessions", createTenantSessionHandler(deps))
	}

	// Settings overrides — see tenancy.EffectiveSettings and
	// the architecture doc.
	tenants.GET("/settings", RequireAdminPermission(rbac.PermissionSettingsRead), getTenantSettingsHandler(deps))
	tenants.PUT("/settings", RequireAdminPermission(rbac.PermissionSettingsWrite), putTenantSettingsHandler(deps))

	// Named upstream credentials that mirror registries reference — outbound
	// auth kurra attaches to a fetch instead of always going anonymous. See
	// internal/upstreamcred.
	tenants.POST("/upstream-credentials", RequireAdminPermission(rbac.PermissionCredentialsWrite), createUpstreamCredentialHandler(deps))
	tenants.GET("/upstream-credentials", RequireAdminPermission(rbac.PermissionCredentialsRead), listUpstreamCredentialsHandler(deps))
	tenants.GET("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsRead), getUpstreamCredentialHandler(deps))
	tenants.PATCH("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsWrite), updateUpstreamCredentialHandler(deps))
	tenants.DELETE("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsWrite), deleteUpstreamCredentialHandler(deps))
	tenants.POST("/upstream-credentials/:upstream_credential_id/verify", RequireAdminPermission(rbac.PermissionCredentialsWrite), verifyUpstreamCredentialHandler(deps))

	// A tenant's mirror and hosted registries — see internal/registries.
	// Reads need registries:read; writes need registries:admin.
	tenants.POST("/registries", RequireAdminPermission(rbac.PermissionRegistriesAdmin), createRegistryHandler(deps))
	tenants.GET("/registries", RequireAdminPermission(rbac.PermissionRegistriesRead), listRegistriesHandler(deps))
	tenants.GET("/registries/:registry_id", RequireAdminPermission(rbac.PermissionRegistriesRead), getRegistryHandler(deps))
	tenants.PATCH("/registries/:registry_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), updateRegistryHandler(deps))
	tenants.DELETE("/registries/:registry_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), deleteRegistryHandler(deps))
	// A hostname is unique across all tenants, so it is addressed on its own
	// rather than under one registry.
	tenants.GET("/registry-hostnames/challenge", RequireAdminPermission(rbac.PermissionRegistriesRead), getHostnameChallengeHandler(deps))
	tenants.DELETE("/registry-hostnames/:hostname", RequireAdminPermission(rbac.PermissionRegistriesAdmin), releaseRegistryHostnameHandler(deps))
	// Gin cannot route a ":restore" suffix after a path parameter, so the
	// lifecycle actions are sub-resources.
	tenants.POST("/registries/:registry_id/restore", RequireAdminPermission(rbac.PermissionRegistriesAdmin), restoreRegistryHandler(deps))
	tenants.POST("/registries/:registry_id/purge", RequireAdminPermission(rbac.PermissionRegistriesHardDelete), purgeRegistryHandler(deps))
	tenants.POST("/registries/:registry_id/cache/purge", RequireAdminPermission(rbac.PermissionRegistriesHardDelete), purgeRegistryCacheHandler(deps))
	// Reserved names of a hosted registry, unique across the organization.
	tenants.GET("/registries/:registry_id/reservations", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listReservationsHandler(deps))
	tenants.POST("/registries/:registry_id/reservations", RequireAdminPermission(rbac.PermissionRegistriesAdmin), addReservationHandler(deps))
	tenants.DELETE("/registries/:registry_id/reservations/:reservation_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), removeReservationHandler(deps))
	// Public keys kurra verifies a hosted registry's signatures against.
	tenants.GET("/registries/:registry_id/signing-keys", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listSigningKeysHandler(deps))
	tenants.POST("/registries/:registry_id/signing-keys", RequireAdminPermission(rbac.PermissionRegistriesAdmin), addSigningKeyHandler(deps))
	tenants.POST("/registries/:registry_id/signing-keys/:key_id/revoke", RequireAdminPermission(rbac.PermissionRegistriesAdmin), revokeSigningKeyHandler(deps))
	// The same keys across every registry of the tenant, one entry per key.
	tenants.GET("/signing-keys", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listTenantSigningKeysHandler(deps))
	// Removal, restore and purge of a hosted npm registry's packages.
	tenants.POST("/registries/:registry_id/npm/remove", RequireAdminPermission(rbac.PermissionNPMDelete), removeNpmHandler(deps))
	tenants.POST("/registries/:registry_id/npm/restore", RequireAdminPermission(rbac.PermissionRegistriesAdmin), restoreNpmHandler(deps))
	tenants.POST("/registries/:registry_id/npm/purge", RequireAdminPermission(rbac.PermissionRegistriesHardDelete), purgeNpmHandler(deps))
	// Permanent record of removed versions; read like the registry itself.
	tenants.GET("/registries/:registry_id/tombstones", RequireAdminPermission(rbac.PermissionRegistriesRead), listTombstonesHandler(deps))
	// The tenant's record of every name ever published to a hosted
	// registry. Names (npm scopes, Maven coordinates) do not fit a path
	// segment, so they travel as query parameters.
	tenants.GET("/ever-hosted", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listEverHostedHandler(deps))
	tenants.DELETE("/ever-hosted", RequireAdminPermission(rbac.PermissionRegistriesAdmin), releaseEverHostedHandler(deps))
	tenants.GET("/shadow-overrides", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listShadowOverridesHandler(deps))
	tenants.PUT("/shadow-overrides", RequireAdminPermission(rbac.PermissionRegistriesAdmin), setShadowOverrideHandler(deps))
	tenants.DELETE("/shadow-overrides", RequireAdminPermission(rbac.PermissionRegistriesAdmin), removeShadowOverrideHandler(deps))

	// Search/inspect what's actually cached — see internal/api/artifacts.go
	// and internal/catalog. /artifacts groups by package (one row per
	// ecosystem+name, with a version_count); /artifacts/versions explodes
	// one package's cached versions; /artifacts/lookup returns one
	// version's full detail; /artifacts/download mints a presigned GET
	// URL for it. All four are fixed literal segments with
	// ecosystem/name/version/path as query parameters, not dynamic path
	// segments — see lookupArtifactHandler's doc comment. Enterprise
	// governance (denylist/isolate) admin routes are registered via
	// ExtendRoutes below, not here.
	tenants.GET("/artifacts", RequireAdminPermission(rbac.PermissionArtifactsRead), listArtifactsHandler(deps))
	tenants.GET("/artifacts/versions", RequireAdminPermission(rbac.PermissionArtifactsRead), listArtifactVersionsHandler(deps))
	tenants.GET("/artifacts/lookup", RequireAdminPermission(rbac.PermissionArtifactsRead), lookupArtifactHandler(deps))
	tenants.GET("/artifacts/download", RequireAdminPermission(rbac.PermissionArtifactsRead), downloadArtifactHandler(deps))

	// Tenant-wide "Security advisories" list — see
	// internal/api/security_advisories.go. Same governance:read
	// permission GET .../security/advisory-verdicts (registered via
	// enterprise/advisoryblock's own ExtendRoutes) already uses:
	// this is the same "why is this artifact flagged" admin persona, and
	// unlike that enterprise-only route, this one is OSS-tier and
	// ungated — raw advisory data has no kurra-side judgment or per-
	// tenant cost to compute.
	tenants.GET("/security/advisories", RequireAdminPermission(rbac.PermissionGovernanceRead), listSecurityAdvisoriesHandler(deps))
	tenants.GET("/security/advisories/row", RequireAdminPermission(rbac.PermissionGovernanceRead), securityAdvisoryRowHandler(deps))
	// Every artifact a gate refused, cached or not.
	tenants.GET("/security/blocked-artifacts", RequireAdminPermission(rbac.PermissionGovernanceRead), listBlockedArtifactsHandler(deps))
	tenants.GET("/security/blocked-artifacts/:entry_id", RequireAdminPermission(rbac.PermissionGovernanceRead), getBlockedArtifactHandler(deps))
	tenants.POST("/security/blocked-artifacts/:entry_id/recheck", RequireAdminPermission(rbac.PermissionGovernanceWrite), recheckBlockedArtifactHandler(deps))

	// Tenant-wide durable audit trail — see internal/api/audit_events.go
	// and internal/audit. Gated by audit:read, not governance:read: a
	// deliberately narrower, compliance-visibility-only permission (see
	// PermissionAuditRead's doc), unlike the OSS-tier/ungated advisories
	// route above.
	tenants.GET("/audit-events", RequireAdminPermission(rbac.PermissionAuditRead), listAuditEventsHandler(deps))
	// CSV/NDJSON evidence download is an enterprise-only capability
	// (entitlement.FeatureAuditExport) — see enterprise/auditexport,
	// registered via ExtendRoutes below, not here.

	// OCI-specific tag/layer structure — see internal/api/oci_images.go
	// and internal/ociimage. /oci-images/tags backs the package detail
	// page's Version selector for docker/helm repos (a tag, not a raw
	// digest); /oci-images/manifest backs its Layers panel, one manifest
	// digest's config/layer/child-manifest breakdown; /oci-images/history
	// backs the same panel's per-layer "created by" command, extracted
	// from the image's config blob the first time it was pulled — see
	// internal/api/oci_image_history.go. /oci-images/chart-metadata is
	// history's Helm-only counterpart — a chart's Chart.yaml-derived
	// fields, extracted from that same config blob the same way — see
	// internal/api/oci_helm_chart_metadata.go.
	tenants.GET("/oci-images/tags", RequireAdminPermission(rbac.PermissionOCIImagesRead), listOCITagsHandler(deps))
	tenants.GET("/oci-images/manifest", RequireAdminPermission(rbac.PermissionOCIImagesRead), getOCIManifestHandler(deps))
	tenants.GET("/oci-images/history", RequireAdminPermission(rbac.PermissionOCIImagesRead), getOCIImageHistoryHandler(deps))
	tenants.GET("/oci-images/build-info", RequireAdminPermission(rbac.PermissionOCIImagesRead), getOCIBuildInfoHandler(deps))
	tenants.GET("/oci-images/chart-metadata", RequireAdminPermission(rbac.PermissionOCIImagesRead), getOCIChartMetadataHandler(deps))

	// Hosted Helm registries are registries of the registry model; their
	// chart upload, listing, removal, restore and purge admin routes are
	// registered via ExtendRoutes below (helmhosted.RegisterRoutes), and the
	// classic chart repository is served under /helm/<slug>/.

	// The tenant's own S3-compatible bucket, the only storage a tenant has.
	// Singular resource (PUT, like .../settings), not a POST-collection like
	// upstreams/credentials, since it's "the" bucket. See internal/bucket.
	tenants.PUT("/bucket", RequireAdminPermission(rbac.PermissionBucketWrite), putBucketHandler(deps))
	tenants.GET("/bucket", RequireAdminPermission(rbac.PermissionBucketRead), getBucketHandler(deps))
	tenants.DELETE("/bucket", RequireAdminPermission(rbac.PermissionBucketWrite), deleteBucketHandler(deps))
	tenants.POST("/bucket/test-connection", RequireAdminPermission(rbac.PermissionBucketTest), bucketTestConnectionHandler(deps))
	tenants.POST("/bucket/assume-role-policies", RequireAdminPermission(rbac.PermissionBucketWrite), assumeRolePoliciesHandler(deps))
	tenants.POST("/bucket/gcp-setup", RequireAdminPermission(rbac.PermissionBucketWrite), gcpSetupHandler(deps))

	// Organization/tenant hierarchy — see internal/org and
	// the architecture doc. Organization creation itself stays
	// bootstrap-only, same as tenant creation was before organizations
	// existed — see internal/app's bootstrap.
	orgs := admin.Group("/organizations/:org_id")
	// Every tenant in the organization — see listOrgTenantsHandler's doc
	// for how this differs from tenants/mine below.
	orgs.GET("/tenants", RequireAdminPermission(rbac.PermissionOrgTenantsRead), listOrgTenantsHandler(deps))
	orgs.GET("/tenants/:tenant_id/roles", RequireAdminPermission(rbac.PermissionOrgTenantsRead), listOrgTenantRolesHandler(deps))
	orgs.POST("/tenants", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), createOrgTenantHandler(deps))
	// Renaming/deleting a tenant are the other half of that same
	// org-level lifecycle decision — see updateOrgTenantHandler/
	// deleteOrgTenantHandler's docs for why these aren't on
	// tenants.PUT("")/tenants.DELETE("") instead.
	orgs.PUT("/tenants/:tenant_id", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), updateOrgTenantHandler(deps))
	orgs.DELETE("/tenants/:tenant_id", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), deleteOrgTenantHandler(deps))
	orgs.POST("/tenants/:tenant_id/restore", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), restoreOrgTenantHandler(deps))
	orgs.POST("/tenants/:tenant_id/purge", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), purgeOrgTenantHandler(deps))
	// Every distinct person across the org's tenants, and granting one
	// of them access to a specific tenant — see listOrgMembersHandler/
	// grantOrgTenantMemberHandler's docs. Same org_tenants:* permission
	// tier as the tenant lifecycle routes just above: managing who's in
	// a tenant, from the org level, is part of managing that tenant.
	orgs.GET("/members", RequireAdminPermission(rbac.PermissionOrgTenantsRead), listOrgMembersHandler(deps))
	orgs.POST("/tenants/:tenant_id/members", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), grantOrgTenantMemberHandler(deps))
	// The tenants of org_id the caller can switch into — see
	// listMyTenantsInOrgHandler's doc. No RequireAdminPermission: same
	// self-scoped-read posture as /organizations above, and a browser
	// session only.
	orgs.GET("/tenants/mine", requireSession, listMyTenantsInOrgHandler(deps))
	orgs.GET("/settings", RequireAdminPermission(rbac.PermissionOrgSettingsRead), getOrgSettingsHandler(deps))
	orgs.PUT("/settings", RequireAdminPermission(rbac.PermissionOrgSettingsWrite), putOrgSettingsHandler(deps))
	orgs.PATCH("/settings", RequireAdminPermission(rbac.PermissionOrgSettingsWrite), patchOrgSettingsHandler(deps))
	orgs.GET("/entitlements", RequireAdminPermission(rbac.PermissionEntitlementsRead), getEntitlementsHandler(deps))
	// Organization-scoped audit trail (org rename/delete, org settings
	// updates — events with no single tenant) — the counterpart to
	// tenants.GET("/audit-events") above for what that route can never
	// surface.
	orgs.GET("/audit-events", RequireAdminPermission(rbac.PermissionOrgAuditRead), listOrgAuditEventsHandler(deps))
	// The org-wide Activity feed: every tenant-scoped event across every
	// live tenant of the org, plus the org-level events above — see
	// listOrgActivityHandler's own doc for why this needs a separate
	// path from /audit-events rather than overloading it.
	orgs.GET("/activity", RequireAdminPermission(rbac.PermissionOrgAuditRead), listOrgActivityHandler(deps))
	// Background jobs. The SaaS edition hides deployment-wide jobs and
	// queue-wide actions from each organization.
	// Every tenant's blocked artifacts.
	orgs.GET("/security/blocked-artifacts", RequireAdminPermission(rbac.PermissionOrgSecurityRead), listOrgBlockedArtifactsHandler(deps))
	orgs.GET("/job-queues", RequireAdminPermission(rbac.PermissionOrgJobsRead), listJobQueuesHandler(deps))
	orgs.POST("/job-queues/:queue/pause", RequireAdminPermission(rbac.PermissionOrgJobsWrite), pauseJobQueueHandler(deps))
	orgs.POST("/job-queues/:queue/resume", RequireAdminPermission(rbac.PermissionOrgJobsWrite), resumeJobQueueHandler(deps))
	orgs.GET("/job-kinds", RequireAdminPermission(rbac.PermissionOrgJobsRead), listJobKindsHandler(deps))
	orgs.GET("/jobs", RequireAdminPermission(rbac.PermissionOrgJobsRead), listJobsHandler(deps))
	orgs.GET("/jobs/:job_id", RequireAdminPermission(rbac.PermissionOrgJobsRead), getJobHandler(deps))
	orgs.POST("/jobs/:job_id/retry", RequireAdminPermission(rbac.PermissionOrgJobsWrite), retryJobHandler(deps))
	orgs.POST("/jobs/:job_id/cancel", RequireAdminPermission(rbac.PermissionOrgJobsWrite), cancelJobHandler(deps))
	orgs.GET("/periodic-jobs", RequireAdminPermission(rbac.PermissionOrgJobsRead), listPeriodicJobsHandler(deps))
	orgs.POST("/periodic-jobs/:kind/runs", RequireAdminPermission(rbac.PermissionOrgJobsWrite), runPeriodicJobHandler(deps))
	// CSV/NDJSON evidence download (both /audit-events/export and
	// /activity/export) is an enterprise-only capability — see
	// enterprise/auditexport, registered via ExtendRoutes below.
	// The organization's own record — distinct from the settings
	// sub-resource above.
	orgs.GET("", RequireAdminPermission(rbac.PermissionOrganizationsRead), getOrganizationHandler(deps))
	orgs.PUT("", RequireAdminPermission(rbac.PermissionOrganizationsWrite), updateOrganizationHandler(deps))
	orgs.GET("/roles", RequireAdminPermission(rbac.PermissionOrganizationsRead), listOrgRolesHandler(deps))
	if deps.OrgMemberships != nil {
		memberships := orgs.Group("/memberships")
		memberships.GET("", RequireAdminPermission(rbac.PermissionOrgMembershipsRead), listOrgMembershipsHandler(deps))
		// No route-level permission: the bootstrap token, which holds no
		// org-scoped permission, may add an organization's first owner.
		// The handler requires org_memberships:write of everyone else.
		memberships.POST("", createOrgMembershipHandler(deps))
		memberships.DELETE("/:user_id", RequireAdminPermission(rbac.PermissionOrgMembershipsWrite), removeOrgMembershipHandler(deps))
	}

	if deps.ExtendRoutes != nil {
		deps.ExtendRoutes(engine, admin, deps)
	}

	return engine
}
