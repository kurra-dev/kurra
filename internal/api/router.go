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
	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/credential"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/githubauth"
	"github.com/kurra-dev/kurra/internal/ociimage"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tombstones"
	"github.com/kurra-dev/kurra/internal/upstream"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	"github.com/kurra-dev/kurra/internal/usage"
)

// MirrorDenier is reservations.Denier's lookup: whether a mirror registry of
// the tenant must refuse a package name.
type MirrorDenier interface {
	MirrorDenied(ctx context.Context, tenantID, ecosystem, name string, addressing registries.Addressing) (reservations.Denial, error)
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

// MavenPublishExtension optionally serves a tenant's own deployed Maven
// artifact instead of (or alongside) the repo1.maven.org mirror — see
// Deps.MavenPublish's doc. ServeArtifact/ServeMetadata try a GET against
// a tenant's own deployed package, reporting false (caller falls through
// to the mirror) if none exists by that path. HandlePut is the full PUT
// handler (mvn deploy) — only ever registered on /maven/*path when
// Deps.MavenPublish is non-nil. Unlike npm, there's no wire-protocol
// delete — see enterprise/mavenpublish's RegisterRoutes for the
// admin-API equivalent.
type MavenPublishExtension interface {
	ServeArtifact(c *gin.Context, principal auth.Principal, path string) (served bool)
	ServeMetadata(c *gin.Context, principal auth.Principal, path string) (served bool)
	HandlePut(c *gin.Context)
}

// NuGetPublishExtension optionally serves a tenant's own pushed NuGet
// package instead of (or alongside) the api.nuget.org mirror — see
// Deps.NuGetPublish's doc. ServeVersions/ServePackageFile try a GET
// against a tenant's own pushed package, reporting false (caller falls
// through to the mirror) if none exists by that id. HandlePush/
// HandleDelete are the full PUT/DELETE handlers (`nuget push`/`nuget
// delete`) — only ever registered on /nuget/v3/push[/*] when
// Deps.NuGetPublish is non-nil.
type NuGetPublishExtension interface {
	ServeVersions(c *gin.Context, principal auth.Principal, id string) (served bool)
	ServePackageFile(c *gin.Context, principal auth.Principal, id, version, filename string) (served bool)
	HandlePush(c *gin.Context)
	HandleDelete(c *gin.Context)
}

// CargoPublishExtension optionally serves a tenant's own published Cargo
// crate instead of (or alongside) the index.crates.io mirror — see
// Deps.CargoPublish's doc. ServeIndex/ServeDownload try a GET against a
// tenant's own published crate, reporting false (caller falls through to
// the mirror) if none exists by that name. HandlePublish is the full PUT
// handler (`cargo publish`); HandleYank/HandleUnyank/HandleOwnersGet/
// HandleOwnersMutate take the crate (and, for yank/unyank, version)
// already parsed by the caller, since cargo's own protocol packs several
// distinct write actions under one wildcard route the same way its GET
// side already does (see cargo.go's cargoHandler doc) — only ever
// registered on /cargo/*path's PUT/DELETE methods when Deps.CargoPublish
// is non-nil.
type CargoPublishExtension interface {
	ServeIndex(c *gin.Context, principal auth.Principal, name string) (served bool)
	ServeDownload(c *gin.Context, principal auth.Principal, name, version string) (served bool)
	HandlePublish(c *gin.Context)
	HandleYank(c *gin.Context, crate, version string)
	HandleUnyank(c *gin.Context, crate, version string)
	HandleOwnersGet(c *gin.Context, crate string)
	HandleOwnersMutate(c *gin.Context, crate string)
}

// PyPIPublishExtension optionally serves a tenant's own uploaded PyPI
// release instead of (or alongside) the pypi.org mirror — see
// Deps.PyPIPublish's doc. ServeSimpleIndex/ServeFile try a GET against a
// tenant's own uploaded project (name already PEP 503-normalized by the
// caller), reporting false (caller falls through to the mirror) if none
// exists by that name. HandleUpload is the full POST handler (`twine
// upload`) — only ever registered on /pypi/legacy/ when
// Deps.PyPIPublish is non-nil. Unlike npm/NuGet/Cargo, there's no
// wire-protocol delete — see enterprise/pypipublish's RegisterRoutes for
// the admin-API equivalent (same shape Maven's own admin-delete uses).
type PyPIPublishExtension interface {
	ServeSimpleIndex(c *gin.Context, principal auth.Principal, normalizedName string) (served bool)
	ServeFile(c *gin.Context, principal auth.Principal, normalizedName, path string) (served bool)
	HandleUpload(c *gin.Context)
}

// GoModulePublishExtension optionally serves a tenant's own uploaded Go
// module instead of (or alongside) the proxy.golang.org mirror — see
// Deps.GoModulePublish's doc. Unlike every other publish extension in
// this file, there's no write method here at all: GOPROXY has no public
// write protocol to mimic, so the write side is a plain /api/v1 admin
// route registered directly (enterprise/gomodpublish.RegisterRoutes,
// via ExtendRoutes — see the self-hosted publish design's Group
// B), not something this interface exposes. ServeMeta handles "@latest"/
// "@v/list" (metaPath, matching goModHandler's own two literal
// suffixes); ServeContent handles a specific version's "info"/"mod"/
// "zip" (ext, matching splitGoModFile's three extensions). Both report
// false (caller falls through to the mirror) if nothing's been uploaded
// by that path.
type GoModulePublishExtension interface {
	ServeMeta(c *gin.Context, principal auth.Principal, escapedModule, metaPath string) (served bool)
	ServeContent(c *gin.Context, principal auth.Principal, escapedModule, version, ext string) (served bool)
}

// TerraformModulePublishExtension optionally serves a tenant's own
// uploaded Terraform module instead of (or alongside) the
// registry.terraform.io mirror — see Deps.TerraformModulePublish's doc.
// Same Group B shape as GoModulePublishExtension: no write method here
// at all, since the module registry protocol has no public write API to
// mimic — the write side is a plain /api/v1 admin route registered
// directly (enterprise/tfmodulepublish.RegisterRoutes, via
// ExtendRoutes). ServeVersions backs the versions-list route;
// ServeDownloadMeta backs the download-metadata route's 204 +
// X-Terraform-Get redirect, pointed at kurra's own archive route using
// tfmodulepublish.PublishedArchiveSentinel instead of a signed upstream-
// URL token (there's no upstream URL to sign); ServeArchive backs that
// archive route once terraformModuleArchiveHandler recognizes the
// sentinel. All three report false (caller falls through to the mirror)
// if nothing's been uploaded by that namespace/name/system(/version).
type TerraformModulePublishExtension interface {
	ServeVersions(c *gin.Context, principal auth.Principal, namespace, name, system string) (served bool)
	ServeDownloadMeta(c *gin.Context, principal auth.Principal, namespace, name, system, version string) (served bool)
	ServeArchive(c *gin.Context, principal auth.Principal, namespace, name, system, version string) (served bool)
}

// ComposerPublishExtension optionally serves a tenant's own published
// Composer repository — see Deps.ComposerPublish's doc. Shaped
// differently from every publish extension above: those all shadow-check
// a tenant's own artifact against one fixed public mirror and fall
// through when nothing's been published. Composer (like apt/rpm) has no
// single fixed mirror at all — a tenant's composerupstream.Upstream row
// carries its own Kind ("mirror" | "published") — so composerHandler
// dispatches every request for a Kind=="published" row unconditionally
// to ServePath instead, with no mirror left to fall through to for that
// specific row. ServePath itself fans out across that one upstream's
// packages.json/p2/.../files/... paths (repoRelativePath is exactly
// composerHandler's own "rest" value) rather than exposing three
// separate Serve* methods, since there's a single admin resource (one
// upstream row) behind all three, not three independently-shadow-checked
// ones. served reports whether repoRelativePath matched a recognized
// shape at all — false means composerHandler writes a generic 404;
// ServePath writes its own 404 directly for a recognized shape naming an
// unknown package/version.
type ComposerPublishExtension interface {
	ServePath(c *gin.Context, principal auth.Principal, upstreamID, slug, repoRelativePath string) (served bool)
	// HostedNames reports which of names ("vendor/name") tenantID hosts
	// in any published upstream, so the advisory API never forwards
	// them.
	HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error)
}

// RPMPublishExtension optionally serves a tenant's own published RPM
// repository — see Deps.RPMPublish's doc. Same Group C shape and same
// reasoning as ComposerPublishExtension: RPM/yum (like apt/composer) has
// no single fixed mirror to shadow-check, so rpmHandler dispatches every
// request for a Kind=="published" rpmupstream.Upstream row
// unconditionally to ServePath, which fans out across that upstream's
// repodata/{repomd.xml,primary.xml.gz,filelists.xml.gz,other.xml.gz} and
// Packages/... paths itself. served has the identical meaning as
// ComposerPublishExtension.ServePath's own doc.
type RPMPublishExtension interface {
	ServePath(c *gin.Context, principal auth.Principal, upstreamID, slug, repoRelativePath string) (served bool)
}

// RubyGemsPublishExtension optionally serves a tenant's own pushed gems
// alongside the rubygems.org mirror — see Deps.RubyGemsPublish's doc.
// ServeInfo/ServeGemFile are ordinary name-keyed shadow-checks (false =
// fall through to the mirror) like CargoPublishExtension's. The compact
// index's `versions` document is different: it's one global, gem-agnostic
// file, so it can't be shadow-checked per name —
// AppendPublishedVersionLines instead composes the tenant's gems into the
// already-proxied mirror body (dropping mirror lines for gem names the
// tenant published) and returns the merged document. HandlePush/
// HandleYank/HandleUnyank are `gem yank` and its inverse (no current `gem` client calls unyank)
// (yank params arrive form-encoded, possibly in a DELETE body).
type RubyGemsPublishExtension interface {
	AppendPublishedVersionLines(ctx context.Context, principal auth.Principal, body []byte) ([]byte, error)
	ServeInfo(c *gin.Context, principal auth.Principal, gemName string) (served bool)
	ServeGemFile(c *gin.Context, principal auth.Principal, filename string) (served bool)
	HandlePush(c *gin.Context)
	HandleYank(c *gin.Context)
	HandleUnyank(c *gin.Context)
}

// HelmRegistryExtension optionally backs tenant-hosted virtual Helm
// registries — see Deps.HelmRegistries's doc. CountRegistries backs
// HostnameQuotaOK's shared hostname-claim quota (an oci_upstreams mirror
// and a virtual registry share one ledger, so both need to count toward
// it); ServeHostname is NewHostRouter's hostname-dispatch hook, tried
// after mirror upstreams fail to match — reporting false means host
// matches no virtual registry, so the caller falls through to fallback.
type HelmRegistryExtension interface {
	CountRegistries(ctx context.Context, tenantID string) (int, error)
	ServeHostname(w http.ResponseWriter, r *http.Request, host string) (served bool)
}

// OrgAccessChecker optionally replaces sameOrg's OSS default check with a
// real org-level role — see Deps.OrgAccess's doc. min is the minimum
// tenancy.OrgRole the action requires; implementations resolve the
// calling principal's actual org role themselves (via their own
// membership state — see enterprise/orgrbac), not from auth.Principal,
// which carries no org-role field.
type OrgAccessChecker interface {
	CanActOnOrg(ctx context.Context, principal auth.Principal, organizationID string, min tenancy.OrgRole) (bool, error)
}

// UpstreamAccessChecker optionally restricts which principal/source IP
// combinations may reach a tenant-configured upstream, beyond ordinary
// tenant-role gating — see Deps.UpstreamAccess's doc. nil (the OSS
// default) means every request that already passed RequireHostTenant is
// allowed, unchanged from today.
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

// Deps holds every dependency the API layer routes requests to.
type Deps struct {
	Registry *registry.Manager
	// UpstreamHTTPClient is the *http.Client every internal/registry/*
	// adapter should fetch through — registry.NewUpstreamHTTPClient(),
	// shared process-wide, tuned above net/http's stock
	// MaxIdleConnsPerHost=2 (see the 2026-09-22 performance audit
	// Finding 2). cmd/kurra sets this on every centrally-registered
	// adapter (Registry above) directly at startup; routes that build an
	// adapter per request instead — internal/api/oci.go, apt.go, and
	// npm.go's tenant-custom-upstream branch, all for the same
	// "dispatched per-tenant at request time" reason registry.Manager
	// can't hold them — read this field to do the same. nil only in a
	// test Deps that doesn't exercise one of those three; falls back to
	// http.DefaultClient at each such call site exactly like before this
	// field existed.
	UpstreamHTTPClient *http.Client
	Gateway            *cache.Gateway
	Tokens             auth.TokenStore
	Tenancy            tenancy.Store
	Org                org.Store
	Upstreams          upstream.Store
	// AptUpstreams is a tenant's configured apt repository upstreams
	// (Debian main, security updates, a PPA, a vendor repo, ...) — apt's
	// own multi-upstream store, path-slug addressed rather than
	// hostname-claimed like Upstreams above (apt's sources.list URI has
	// no forced-addressing constraint requiring a dedicated hostname per
	// upstream). Unlike the enterprise-gated *PublishExtension fields
	// below, this is unconditionally wired — apt pull-through, like
	// every other ecosystem's, is a base-tier capability. See
	// internal/aptupstream and the apt ecosystem design.
	AptUpstreams aptupstream.Store
	// ComposerUpstreams is a tenant's configured Composer repository
	// upstreams (Packagist itself, a private Packagist instance, a
	// Satis-generated static repo, ...) — Composer's own multi-upstream
	// store, path-slug addressed like AptUpstreams above, for the same
	// "no forced-addressing constraint requiring a dedicated hostname"
	// reason. Unconditionally wired, same base-tier posture as
	// AptUpstreams. See internal/composerupstream and
	// docs/composer/README.md.
	ComposerUpstreams composerupstream.Store
	// RPMUpstreams is a tenant's configured yum/dnf repository upstreams
	// (EPEL, Fedora, CentOS/RHEL, a vendor repo, ...) — RPM's own
	// multi-upstream store, path-slug addressed like AptUpstreams above,
	// for the same "no forced-addressing constraint requiring a
	// dedicated hostname" reason. Unconditionally wired, same base-tier
	// posture as AptUpstreams. See internal/rpmupstream and
	// docs/rpm/README.md.
	RPMUpstreams rpmupstream.Store
	Credentials  credential.Store
	// UpstreamCredentials is the named, encrypted credential object
	// mirror registries reference (internal/upstreamcred), as opposed to
	// Credentials above, the per-ecosystem credential.
	UpstreamCredentials upstreamcred.Store
	// Registries backs the registries admin API (internal/registries).
	// Nil leaves those routes unable to serve; cmd/kurra always wires it.
	Registries registries.Store
	// RegistryInvalidator is told about every registry the admin API
	// changes, so the request-resolution cache (registries.Resolver) never
	// serves a stale row. Nil is fine when nothing caches.
	RegistryInvalidator registries.Invalidator
	// Reservations backs the per-registry name reservation routes
	// (internal/reservations).
	Reservations reservations.Store
	// EverHosted backs the ever-hosted name routes: the tenant's record of
	// every name published to a hosted registry.
	EverHosted reservations.EverHostedStore
	// EverHostedPurgeCheck says whether every version of a name has been
	// purged, which lets an ever-hosted name be released without an
	// explicit confirmation. Each ecosystem registers its own checker in a
	// reservations.PurgeCheckers; nil means the confirmation is always
	// needed.
	EverHostedPurgeCheck reservations.PurgeChecker
	// ShadowOverrides backs the per-name guardrail overrides.
	ShadowOverrides reservations.OverrideStore
	// Guardrail checks a new exact-name reservation against the names the
	// tenant's mirrors serve (reservations.Guardrail). Nil skips the check.
	Guardrail ReservationGuardrail
	// HostedNameFinders refuse a reservation that covers a name another
	// hosted registry of the organization already holds
	// (reservations.HostedNameFinders). Nil skips the check.
	HostedNameFinders HostedNameFinder
	// DenyInvalidator is told about reservation and ever-hosted changes so
	// cached mirror deny decisions are dropped at once. Nil is fine when
	// nothing caches.
	DenyInvalidator reservations.Invalidator
	// MirrorDenier decides which names a mirror registry must refuse
	// (reserved by a hosted registry or ever hosted in the tenant). The npm
	// mirror consults it for packuments, versions, tarballs and audits; nil
	// disables the check.
	MirrorDenier MirrorDenier
	// NpmMaxMetadataBytes caps an npm mirror's buffered upstream metadata
	// body; zero means registry.DefaultMaxMetadataBytes.
	NpmMaxMetadataBytes int64
	// SigningKeys backs the public signing keys registered on hosted
	// registries (internal/signingkeys).
	SigningKeys signingkeys.Store
	// Tombstones backs the tombstone listing of a registry.
	Tombstones tombstones.Store
	// RegistryContent resolves the blob store holding a tenant's registry
	// content, for purging a removed registry. Nil makes purge fail with
	// 501, as does a store without storage.PrefixStore.
	RegistryContent func(ctx context.Context, tenantID string) (storage.Store, error)
	// RegistryPurgeHooks delete the per-ecosystem rows of a purged registry
	// (registries.Purger.Hooks).
	RegistryPurgeHooks []registries.PurgeHook
	// RegistryResolver maps a request's path slug to a registry for the
	// path-addressed ecosystem routes (npm). Nil leaves those routes
	// unregistered.
	RegistryResolver *registries.Resolver
	// BaseURL is this instance's public base URL (KURRA_BASE_URL), used
	// to build the registry URLs written into generated metadata. Empty
	// (tests only) falls back to the request's own scheme and host.
	BaseURL string
	Usage   usage.Store

	// Catalog backs artifact search/inspect (internal/api/artifacts.go) —
	// nil until cmd/kurra wires a postgres-backed catalog.Store, in which
	// case the endpoints degrade to an empty result/404 rather than a
	// 500, same posture as every other optional Deps field below.
	Catalog catalog.Reader

	// OCIImages backs the OCI-specific tag/manifest-structure bookkeeping
	// internal/api/oci.go records at its three manifest touch points (a
	// tag-addressed pull, a digest-addressed pull, and a push) and
	// internal/api/oci_images.go reads back — see internal/ociimage's
	// package doc for why this is separate from Catalog. nil until
	// cmd/kurra wires a postgres-backed ociimage.Store, in which case
	// recording is skipped and the oci-images endpoints degrade to an
	// empty result, same posture as Catalog above.
	OCIImages ociimage.Store

	// Advisory backs the shared, non-tenant-scoped npm advisory cache in
	// front of proxyNpmSecurity's advisories/bulk and audits/quick
	// handling (internal/api/npm.go) — see internal/advisory's package
	// doc. nil (the default) means every npm audit call live-proxies
	// uncached, unchanged from before this existed — same posture as
	// Catalog/OCIImages above. Even when non-nil, it's only ever
	// consulted for a tenant resolved to the shared default npm
	// upstream — a tenant with their own npm_upstream_url configured
	// always takes the uncached live-proxy path instead, licensed or
	// not, since a private upstream's advisory data isn't safe to fold
	// into this shared cache. See resolveNpmAdapter and
	// proxyNpmSecurity's doc.
	Advisory *advisory.Resolver

	// OSV backs the generic, ecosystem-agnostic vulnerability check in
	// vulnerabilitiesForDetail for every ecosystem npm's own separate
	// Advisory system doesn't cover — see internal/osv's package doc
	// and vulnerabilitiesForDetail's own doc for exactly which
	// ecosystems that is today. nil (the default) means every one of
	// those ecosystems reports not_available, same degrade-gracefully
	// posture as Catalog/OCIImages above. Even non-nil, a given
	// ecosystem still reports not_checked until its own OSV sync has
	// completed at least once (GetSyncState) — proactive ingestion is
	// an enterprise-only capability (enterprise/osvingest), so an OSS
	// build's Store, though real and unconditionally wired, normally
	// stays empty forever; this is what keeps that from silently
	// reading as a fabricated "no known advisories."
	OSV osv.Store

	// TerraformAttestations backs the Terraform-specific signature
	// verification result artifacts.go's lookupArtifactHandler reads back
	// into artifactDetail.Attestations — see
	// internal/registry/terraform's package doc for where the write side
	// (registry/terraform.Adapter.Fetch) records it. nil until
	// cmd/kurra wires a postgres-backed store, in which case Attestations
	// always reports notAvailableAttestations, same posture as Catalog
	// above.
	TerraformAttestations terraform.AttestationReader

	// Provenance backs SLSA/in-toto build-provenance verification status
	// for a self-produced artifact — artifacts.go's lookupArtifactHandler
	// reads it back into artifactDetail.Attestations, tried before
	// TerraformAttestations (see attestationsForDetail). nil until
	// cmd/kurra wires enterprise/provenance's Postgres-backed store, in
	// which case Attestations falls through to TerraformAttestations (or
	// notAvailableAttestations if that's nil too), same
	// degrade-gracefully posture as TerraformAttestations itself. See
	// the SLSA attestation design.
	Provenance ProvenanceReader

	// Blocklist optionally reports an artifact's current manual
	// governance status (denylist/isolate) on the detail response — see
	// cache.BlocklistChecker's doc. nil (the OSS default) means every
	// artifact reports "allow": the same Gateway.Blocklist instance
	// cmd/kurra wires into the fetch path, reused here for read-only
	// status display rather than a second enterprise-specific interface.
	Blocklist cache.BlocklistChecker

	// HelmRegistries optionally serves tenant-hosted virtual Helm
	// registries — distinct from Upstreams' pull-through mirrors, no
	// upstream_host involved. nil (the default) means no virtual
	// registries exist: HostnameQuotaOK counts zero, and NewHostRouter
	// never matches a hostname to one. A real implementation (the full
	// admin CRUD, OCI + classic protocols, GC, catalog sync) is an
	// enterprise-only capability — see HelmRegistryExtension's doc and
	// the architecture doc's "Extending kurra" section.
	HelmRegistries HelmRegistryExtension

	// NpmHosted serves the npm registries of kind hosted under /npm/<slug>/.
	// cmd/kurra always sets it; when nil (router tests that don't exercise
	// hosted registries) a hosted registry answers 404.
	NpmHosted NpmHosted

	// MavenPublish optionally serves a tenant's own deployed Maven
	// artifacts — Maven's analog of npm's hosted packages: no separate "registry"
	// resource, a tenant's packages live under their tenant ID directly
	// on the existing /maven/ route. Nil (the default) means every
	// /maven/ request is the repo1.maven.org mirror, and PUT isn't
	// registered at all — unchanged from before this existed. A real
	// implementation is an enterprise-only capability — see
	// MavenPublishExtension's doc and the architecture doc's "Extending
	// kurra" section.
	MavenPublish MavenPublishExtension

	// NuGetPublish optionally serves a tenant's own pushed NuGet
	// packages. Nil (the default) means every /nuget/ request is the
	// api.nuget.org mirror (the service index drops PackagePublish),
	// and the push route isn't registered at all. A real
	// implementation is an enterprise-only capability — see
	// NuGetPublishExtension's doc and the architecture doc's "Extending
	// kurra" section.
	NuGetPublish NuGetPublishExtension

	// CargoPublish optionally serves a tenant's own published Cargo
	// crates. Nil (the default) means every /cargo/ request is the
	// index.crates.io mirror, and PUT/DELETE aren't registered at all
	// (config.json's "api" still points at kurra). A real
	// implementation is an enterprise-only capability — see
	// CargoPublishExtension's doc and the architecture doc's "Extending
	// kurra" section.
	CargoPublish CargoPublishExtension

	// PyPIPublish optionally serves a tenant's own uploaded PyPI
	// releases. Nil (the default) means every /pypi/ request is the
	// pypi.org mirror, and POST /pypi/legacy/ isn't registered at all.
	// A real implementation is an enterprise-only capability — see
	// PyPIPublishExtension's doc and the architecture doc's "Extending
	// kurra" section.
	PyPIPublish PyPIPublishExtension

	// GoModulePublish optionally serves a tenant's own uploaded Go
	// modules. Nil (the default) means every /go/ request is the
	// proxy.golang.org mirror, and the admin upload endpoint isn't
	// registered at all. A real implementation is an enterprise-only
	// capability — see GoModulePublishExtension's doc and
	// the architecture doc's "Extending kurra" section.
	GoModulePublish GoModulePublishExtension

	// TerraformModulePublish optionally serves a tenant's own uploaded
	// Terraform modules. Nil (the default) means every module-registry
	// request is the registry.terraform.io mirror, and the admin upload
	// endpoint isn't registered at all. A real implementation is an
	// enterprise-only capability — see TerraformModulePublishExtension's
	// doc and the architecture doc's "Extending kurra" section.
	TerraformModulePublish TerraformModulePublishExtension

	// ComposerPublish optionally serves a tenant's own published Composer
	// upstreams (rows with Kind=="published" — see
	// composerupstream.Upstream.Kind's doc). Nil (the default) means
	// composerHandler treats every resolved upstream as a mirror
	// regardless of its Kind, and the admin package-upload endpoint isn't
	// registered at all — so a "published" row an OSS/unlicensed
	// deployment somehow has 404s instead of ever being served. A real
	// implementation is an enterprise-only capability — see
	// ComposerPublishExtension's doc and the architecture doc's
	// "Extending kurra" section.
	ComposerPublish ComposerPublishExtension

	// RubyGemsPublish optionally serves a tenant's own pushed gems. Nil
	// (the default) means every /rubygems/ request is the rubygems.org
	// mirror and push/yank routes aren't registered at all. A real
	// implementation is an enterprise-only capability — see
	// RubyGemsPublishExtension's doc.
	RubyGemsPublish RubyGemsPublishExtension

	// RPMPublish optionally serves a tenant's own published RPM
	// upstreams (rows with Kind=="published") — same nil-default posture
	// as ComposerPublish. A real implementation is an enterprise-only
	// capability — see RPMPublishExtension's doc and
	// the architecture doc's "Extending kurra" section.
	RPMPublish RPMPublishExtension

	// GitHubAuth optionally serves "Sign in with GitHub" — kurra's
	// OSS-baseline human login (see internal/githubauth's package doc),
	// compiled into every build but only wired up when
	// KURRA_GITHUB_CLIENT_ID/KURRA_GITHUB_CLIENT_SECRET are set (and a
	// default tenant is resolved — explicitly configured or, in a
	// single-tenant deployment, auto-resolved; see
	// cmd/kurra/github_auth.go's resolveDefaultTenant). nil (the default,
	// e.g. an unconfigured deployment) means the /oauth/github/* routes
	// below aren't registered at all. Unlike HelmRegistries/NpmPublish
	// above, this isn't an enterprise-only capability — it's core OSS
	// behavior that just happens to be off until configured.
	GitHubAuth *githubauth.Handler

	// Sessions backs the browser-cookie half of withAdminAuth (see
	// the session auth design) — nil (the default) means the admin
	// API accepts bearer tokens only, exactly as before this existed,
	// and /oauth/logout isn't registered at all. Non-nil once
	// cmd/kurra wires a session.Store up; independent of GitHubAuth,
	// since any login flow (GitHub today, an enterprise SSO callback
	// later) creates sessions through the same Store.
	Sessions session.Store

	// SessionMaxLifetime/SessionIdleTimeout are the deployment's
	// configured session lifetime defaults (config.Config's own fields
	// of the same name) — createTenantSessionHandler needs these to
	// mint a switched-to session the same way githubauth.Handler.signIn
	// does, since it isn't itself a githubauth.Handler method. Zero
	// value only if Sessions is also nil (switching is unreachable
	// without a session store anyway).
	SessionMaxLifetime time.Duration
	SessionIdleTimeout time.Duration

	// Audit records admin-API security actions — currently just
	// revokeUserSessionsHandler's "log this user out everywhere" (see
	// the session auth design D10). Optional; nil just means those
	// events go unrecorded, same posture as githubauth.Handler.Audit.
	Audit *audit.Logger
	// AuditStore is the durable read side — internal/api/audit_events.go's
	// listAuditEventsHandler. Audit above is the write/log side; both
	// are backed by the same postgres.Store when configured, see
	// cmd/kurra/main.go.
	AuditStore audit.Store

	// DevLoginHandler optionally serves a static-credential, dev-only
	// login endpoint (POST /oauth/devlogin/login) for local Playwright
	// e2e runs — see internal/devlogin's package doc. nil (the default)
	// means that route isn't registered at all, exactly as if it never
	// existed. Deliberately typed as a plain gin.HandlerFunc rather than
	// a *devlogin.Handler: this package must never import
	// internal/devlogin, or the static credential it hardcodes would be
	// linked into every build that imports this one — i.e. every build,
	// period — instead of only a binary built with `-tags devlogin` (see
	// cmd/kurra/devlogin_enabled.go/devlogin_disabled.go).
	DevLoginHandler gin.HandlerFunc

	// Buckets is the admin-CRUD store for tenant-owned S3 buckets —
	// distinct from cache.Gateway.Buckets, the request-path resolver
	// built on top of it. See internal/bucket.
	Buckets bucket.Store
	// BucketTester backs the admin console's "Test connection" action
	// (internal/api/bucket.go's bucketTestConnectionHandler) — a real
	// connectivity round trip (AssumeRole + a cheap S3 call, or a direct
	// S3 call for auth_mode static) against the tenant's already-saved
	// bucket config, deliberately never a client-supplied one (testing
	// an arbitrary role_arn/endpoint/key the caller doesn't actually own
	// isn't a legitimate action for this endpoint). nil (the default,
	// matching Buckets never being resolved either when
	// KURRA_TENANT_BUCKETS_REQUIRED is unset) means the route reports
	// not_found — same degrade-gracefully posture as every other
	// optional Deps field. See internal/bucket.Tester's doc.
	BucketTester bucket.Tester
	// AWSAssumerRoleARN is kurra's own IAM role ARN, templated into
	// PUT .../bucket's trust-policy response — see internal/api/bucket.go.
	AWSAssumerRoleARN string
	// PresignTTL bounds an OCI blob GET/PUT presigned URL's lifetime —
	// see internal/api/oci.go.
	PresignTTL time.Duration
	// DefaultStorage describes the deployment's own default blob store —
	// what a tenant with no bucket of their own configured falls back
	// to. Populated once in cmd/kurra/main.go from the same Config
	// fields that chose the store itself — see getDefaultStorageHandler.
	DefaultStorage DefaultStorageInfo

	// RateLimitTokens/RateLimitConcurrency back TenantRateLimit — shared
	// across every request, not per-route state, so they're built once in
	// main.go like every other store here. Per-tenant policy (rps/burst/
	// concurrency) comes from Gateway.Settings (tenancy.EffectiveSettings);
	// RateLimitDefault* are only the fallback for a tenant with no
	// override configured — see the architecture doc.
	RateLimitTokens             ratelimit.Limiter
	RateLimitConcurrency        ratelimit.Concurrency
	RateLimitDefaultRPS         float64
	RateLimitDefaultBurst       int
	RateLimitDefaultConcurrency int
	// RateLimitTokensDistributed/RateLimitConcurrencyDistributed are the
	// Valkey-backed alternative to RateLimitTokens/RateLimitConcurrency
	// above — non-nil only when enterprise + KURRA_VALKEY_ADDR is
	// configured. checkTenantRateLimit picks between the two per request
	// via entitlement.FeatureDistributedRuntime, since a single process
	// serves organizations on both sides of that license — see its doc.
	RateLimitTokensDistributed      ratelimit.Limiter
	RateLimitConcurrencyDistributed ratelimit.Concurrency
	// RateLimitRejections counts requests checkTenantRateLimit rejected —
	// see its doc. Built once in cmd/kurra alongside RateLimitTokens/
	// RateLimitConcurrency; a real no-op (never nil) when metrics are
	// disabled, same posture as TracerProvider/MeterProvider below.
	RateLimitRejections metric.Int64Counter

	// TracerProvider/MeterProvider back TracingMiddleware and every other
	// package's own instrumentation (internal/cache.WithObservability,
	// internal/storage.NewInstrumentedStore, ...) — see
	// internal/observability.Setup. Never nil: cmd/kurra always passes
	// Providers's fields, genuine no-ops when tracing/metrics are
	// disabled.
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider

	// UpstreamAccess optionally restricts which principal/source IP
	// combinations may reach a tenant-configured upstream — see
	// UpstreamAccessChecker's doc. nil (the OSS default) applies no
	// restriction beyond ordinary tenant-role gating.
	UpstreamAccess UpstreamAccessChecker

	// Entitlement resolves what a deployment is actually licensed for —
	// see internal/entitlement. Never nil: main.go always wires at least
	// entitlement.Static{} (the OSS default, which never overrides
	// anything). A real, license-key-checked Checker is an enterprise-only
	// capability.
	Entitlement entitlement.Checker

	// OrgAccess optionally replaces sameOrg's default "any admin token
	// for a tenant within the organization" check with a real org-level
	// role (Owner/Auditor/Viewer) — see internal/api/rbac.go's sameOrg.
	// nil (the OSS default) keeps today's behavior exactly. A real
	// implementation is an enterprise-only capability — see
	// OrgAccessChecker's doc.
	OrgAccess OrgAccessChecker

	// Profile optionally resolves a signed-in principal's display
	// metadata (avatar, name, login handle) for meHandler — see
	// ProfileResolver's doc. nil means meResponse just omits those
	// fields, same as a resolver that found nothing.
	Profile ProfileResolver

	// PermissionResolver resolves a principal's role to its permission
	// set at token-verification time — see PermissionResolver's doc and
	// the RBAC model review. nil (no resolver wired —
	// shouldn't happen outside a test that never exercises an
	// RBAC-gated route) means every RequirePermission/
	// RequireAdminPermission check on a route reached through this Deps
	// denies unconditionally — see HasPermission's doc; internal/rbac/
	// rbactest is the fixture tests should wire instead. cmd/kurra wires
	// a real, Postgres-backed one.
	PermissionResolver *PermissionResolver

	// RBAC resolves role names against the roles table — used by
	// createTokenHandler/putTenantUserRoleHandler (and, via the exported
	// ValidateRoleName, enterprise/sso's createConnectionHandler) to
	// validate a `role`/`default_role` request field the same way
	// PermissionResolver resolves one for enforcement, without switching
	// any of them to a role_id-based wire contract (see
	// the RBAC model review's "Admin API compatibility
	// note"). Mandatory since Phase 3's cutover — nil denies every role
	// name rather than falling back to a hardcoded list; see
	// ValidateRoleName's doc. cmd/kurra wires a real, Postgres-backed one;
	// a test exercising any of the above must wire internal/rbac/rbactest's
	// fixture.
	RBAC rbac.Store

	// WebUI, if non-nil, is the built web console's dist/ contents (see
	// web/embed.go) — served at /dashboard/* by registerSPARoutes. nil
	// (the default) means /dashboard/* isn't registered at all: cmd/kurra only sets
	// this when KURRA_WEB_UI_ENABLED is set, so the console ships dark
	// until an operator opts in. Rooted at dist/'s contents, not "dist"
	// itself — the caller fs.Sub's that off first.
	WebUI fs.FS

	// WebNewUI is the same for the new console (web-new/embed.go), served at
	// /dashboard-new/* whenever non-nil (cmd/kurra always sets it). Independent of WebUI.
	WebNewUI fs.FS

	// ExtendRoutes, if non-nil, lets a build register additional routes
	// after core setup — e.g. the virtual-Helm-registry admin CRUD
	// endpoints, an enterprise-only capability whose handlers need a full
	// gin.RouterGroup (shared middleware chain), not just a nil-checked
	// Deps field the way NpmPublish's PUT/DELETE are. nil (the OSS
	// default) registers nothing. See the architecture doc's "Extending
	// kurra" section.
	ExtendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps Deps)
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
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	// TracingMiddleware outermost of all — the span should encompass the
	// whole request, including whatever gin.Recovery() has to step in for,
	// same reasoning that already puts RequestLogger ahead of Recovery.
	// TraceIDHeader must run after TracingMiddleware (a span must already
	// exist in context) and before RequestLogger/Recovery (the header has
	// to be queued before any handler starts writing a body) — gin's
	// c.Next() cascade makes both hold given this order.
	engine.Use(TracingMiddleware(deps.TracerProvider, deps.MeterProvider), TraceIDHeader(), RequestLogger(), gin.Recovery())

	engine.GET("/healthz", handleHealth)

	// The web console — see Deps.WebUI's doc. No-op (registers nothing)
	// when nil.
	registerSPARoutes(engine, deps.WebUI)
	registerStrictSPARoutesAt(engine, "/dashboard-new", deps.WebNewUI)

	// Redoc over the spec generated by `make openapi-gen` — see
	// docs/openapi and the architecture doc. Unauthenticated: it documents
	// shapes and paths, not tenant data. Three plain routes rather than a
	// UI-library wildcard handler: docs/openapi embeds exactly the spec,
	// the Redoc bundle, and the page that wires them together, so there's
	// nothing left for a router to dispatch across.
	engine.GET("/docs", func(c *gin.Context) {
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

	pypiGroup := engine.Group("/pypi")
	pypiGroup.GET("/simple/:name/", withPypiAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), pypiSimpleHandler(deps))
	pypiGroup.GET("/files/:name/*path", withPypiAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), pypiFileHandler(deps))
	// `twine upload` backs a tenant's own uploaded releases — an
	// enterprise-only capability (see PyPIPublishExtension), so only
	// registered at all when deps.PyPIPublish is non-nil. Same
	// write-vs-read gating posture as every other publish route:
	// RequirePermission(rbac.PermissionPyPIPublish). No DELETE here —
	// twine's own wire protocol has no delete; see
	// enterprise/pypipublish.RegisterRoutes for the admin-API
	// equivalent.
	if deps.PyPIPublish != nil {
		pypiGroup.POST("/legacy/", withPypiAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionPyPIPublish), deps.PyPIPublish.HandleUpload)
	}

	nugetGroup := engine.Group("/nuget")
	nugetGroup.GET("/v3/index.json", withNugetAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), nugetIndexHandler(deps))
	// :version/:filename registered before the static index.json sibling
	// below — gin's route tree only resolves a static-vs-param conflict
	// under the same parent correctly when the param route is inserted
	// first (verified empirically; reversed order 404s the param route).
	nugetGroup.GET("/v3-flatcontainer/:id/:version/:filename", withNugetAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), nugetPackageHandler(deps))
	nugetGroup.GET("/v3-flatcontainer/:id/index.json", withNugetAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), nugetVersionsHandler(deps))
	// `nuget push`/`nuget delete` back a tenant's own pushed packages —
	// an enterprise-only capability (see NuGetPublishExtension), so only
	// registered at all when deps.NuGetPublish is non-nil. Same
	// write-vs-read gating posture as npm/Maven's own PUT above:
	// RequirePermission(rbac.PermissionNuGetPublish), not just token
	// validity.
	if deps.NuGetPublish != nil {
		nugetGroup.PUT("/v3/push", withNugetAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionNuGetPublish), deps.NuGetPublish.HandlePush)
		nugetGroup.DELETE("/v3/push/:id/:version", withNugetAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionNuGetPublish), deps.NuGetPublish.HandleDelete)
	}

	// RubyGems — see rubygems.go's doc comments. Fixed public upstream
	// (rubygems.org), same registration shape as npm/PyPI/NuGet above —
	// unlike apt/composer/rpm, there's no per-tenant multi-upstream CRUD
	// here.
	rubygemsGroup := engine.Group("/rubygems")
	rubygemsGroup.GET("/versions", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), rubygemsVersionsHandler(deps))
	rubygemsGroup.GET("/info/:name", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), rubygemsInfoHandler(deps))
	rubygemsGroup.GET("/gems/:filename", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), rubygemsGemFileHandler(deps))
	// `gem push`/`gem yank` back a tenant's own gems — an enterprise-only
	// capability (see RubyGemsPublishExtension), so only registered when
	// deps.RubyGemsPublish is non-nil, gated by rubygems:publish like
	// every other publish route.
	if deps.RubyGemsPublish != nil {
		rubygemsGroup.POST("/api/v1/gems", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionRubyGemsPublish), deps.RubyGemsPublish.HandlePush)
		rubygemsGroup.DELETE("/api/v1/gems/yank", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionRubyGemsPublish), deps.RubyGemsPublish.HandleYank)
		rubygemsGroup.PUT("/api/v1/gems/unyank", withRubyGemsAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionRubyGemsPublish), deps.RubyGemsPublish.HandleUnyank)
	}

	// Go modules — see gomod.go's doc comment.
	engine.GET("/go/*module", withGoAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), goModHandler(deps))

	// Cargo (Rust) — see cargo.go's cargoHandler doc for why this is one
	// route rather than three. `cargo publish`/yank/unyank/owners back a
	// tenant's own published crates — an enterprise-only capability (see
	// CargoPublishExtension), so PUT/DELETE are only registered at all
	// when deps.CargoPublish is non-nil; both are single wildcard routes
	// for the same gin routing reason the GET side already is (see
	// cargoHandler's doc) — cargoWriteHandler/cargoDeleteHandler dispatch
	// internally by sub-path. Same write-vs-read gating posture as every
	// other publish route: RequirePermission(rbac.PermissionCargoPublish).
	engine.GET("/cargo/*path", withCargoAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), cargoHandler(deps))
	if deps.CargoPublish != nil {
		engine.PUT("/cargo/*path", withCargoAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionCargoPublish), cargoWriteHandler(deps))
		engine.DELETE("/cargo/*path", withCargoAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionCargoPublish), cargoDeleteHandler(deps))
	}

	// Maven — see maven.go. PUT (mvn deploy) back a tenant's own deployed
	// artifacts — an enterprise-only capability (see
	// MavenPublishExtension), so only registered at all when
	// deps.MavenPublish is non-nil. Same write-vs-read gating posture as
	// npm's PUT above: RequirePermission(rbac.PermissionMavenPublish),
	// not just token validity. No DELETE here — mvn deploy's own wire
	// protocol has no delete; see enterprise/mavenpublish.RegisterRoutes
	// for the admin-API equivalent.
	engine.GET("/maven/*path", withMavenAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), mavenHandler(deps))
	if deps.MavenPublish != nil {
		engine.PUT("/maven/*path", withMavenAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), RequirePermission(rbac.PermissionMavenPublish), deps.MavenPublish.HandlePut)
	}

	// apt — see apt.go's aptHandler doc. Unlike docker/helm below, apt's
	// sources.list URI has no forced-addressing constraint, so a tenant's
	// (possibly several, simultaneous) configured upstreams are
	// dispatched by a path segment on this engine — {upstream_slug} —
	// rather than by Host. One wildcard route, dispatched internally by
	// sub-path, same gin-routing reason cargoHandler's own single route
	// is (see its doc). Pull-through only for now — no PUT/DELETE; see
	// the apt ecosystem design's non-goals.
	engine.GET("/apt/*path", withAptAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), aptHandler(deps))

	// Composer — see composer.go's composerHandler doc. Same
	// per-tenant-multi-upstream shape as apt immediately above (a
	// Composer repository URL has no forced-addressing constraint
	// either), dispatched the same way: one wildcard route, split
	// internally by sub-path.
	engine.GET("/composer/*path", withComposerAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), composerHandler(deps))
	// POST is only the security-advisory API (composerAdvisoryPath).
	engine.POST("/composer/*path", withComposerAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), composerHandler(deps))

	// RPM/yum — see rpm.go's rpmHandler doc. Same per-tenant-multi-upstream
	// shape as apt/composer above (a yum/dnf repository baseurl has no
	// forced-addressing constraint either), dispatched the same way: one
	// wildcard route, split internally by sub-path. Pull-through only for
	// now — no PUT/DELETE; see docs/rpm/README.md.
	engine.GET("/rpm/*path", withRPMAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), rpmHandler(deps))

	// Docker/OCI + Helm are NOT here — see oci.go's NewHostRouter doc
	// comment. Real OCI clients only ever address "<host>/v2/..." with no
	// path prefix, so tenant-configured upstreams are dispatched by Host
	// header ahead of this engine (wired up in cmd/kurra/main.go), not
	// a route on it.

	// Terraform (providers + modules) — see terraform.go's doc comment.
	engine.GET("/.well-known/terraform.json", terraformDiscoveryHandler)

	// The three routes below implement `terraform login`/`tofu login` —
	// see terraform_oauth.go's package doc. No revoke/logout route: the
	// token this flow issues is an ordinary auth.Token, revoked the same
	// way any other token is (DELETE
	// /api/v1/tenants/{tenantID}/tokens/{tokenID}) — a session (which does
	// have its own /oauth/logout below) is only ever what authorized
	// issuing it, never what this flow itself hands back.
	//
	// /authorize is unlike the other two: it's not part of the login.v1
	// spec (kurra's discovery document never advertises it) — it's the
	// JSON action web/src/routes/terraform-authorize.tsx calls, so it's
	// behind withAdminAuth like any other session-authenticated route,
	// not registered inside oauthGroup's spec-facing pair below it.
	oauthGroup := engine.Group("/oauth/terraform")
	oauthGroup.GET("/authz", terraformAuthzHandler)
	oauthGroup.POST("/authorize", withAdminAuth(deps.Tokens, deps.Sessions, deps.PermissionResolver), terraformAuthorizeHandler)
	oauthGroup.POST("/token", terraformTokenHandler(deps))

	// "Sign in with GitHub" — kurra's OSS-baseline human login, only
	// registered once configured (see Deps.GitHubAuth's doc). Arbitrary
	// non-GitHub IdPs (enterprise/sso, /sso/:connection_id/...) are an
	// enterprise-only capability registered via ExtendRoutes below.
	if deps.GitHubAuth != nil {
		githubGroup := engine.Group("/oauth/github")
		githubGroup.GET("/login", deps.GitHubAuth.LoginHandler())
		githubGroup.GET("/callback", deps.GitHubAuth.CallbackHandler())
		// The two screens CallbackHandler redirects to instead of
		// signing straight in — see githubauth.ErrOnboardingRequired/
		// ErrSelectOrganizationRequired's docs and
		// github_onboarding.go's package doc.
		githubGroup.GET("/onboarding", githubOnboardingInfoHandler)
		githubGroup.POST("/onboarding", githubCompleteOnboardingHandler(deps))
		githubGroup.GET("/select-organization", githubSelectOrganizationInfoHandler(deps))
		githubGroup.POST("/select-organization", githubCompleteSelectOrganizationHandler(deps))
		githubGroup.POST("/select-organization/new-organization", githubSelectOrganizationNewOrgHandler)
	}

	// Logout is independent of GitHubAuth — it ends whatever session
	// exists regardless of which login flow created it (GitHub today, an
	// enterprise SSO callback later), so it's only gated on Sessions
	// being configured at all. See the session auth design D7/D8.
	if deps.Sessions != nil {
		engine.POST("/oauth/logout", logoutHandler(deps))
	}

	// Static-credential dev-only login, for Playwright e2e — see
	// Deps.DevLoginHandler's doc. Only ever non-nil in a binary built
	// with `-tags devlogin`.
	if deps.DevLoginHandler != nil {
		engine.POST("/oauth/devlogin/login", deps.DevLoginHandler)
	}

	providersGroup := engine.Group("/terraform/providers/v1")
	providersGroup.GET("/:namespace/:type/versions", withTerraformAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), terraformProviderVersionsHandler)
	providersGroup.GET("/:namespace/:type/:version/download/:os/:arch", withTerraformAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), terraformProviderDownloadMetaHandler)
	// The archive route below is deliberately NOT withTerraformAuth, and
	// registered after the :namespace-based routes above for the same
	// route-tree-ordering reason as nuget's group: it self-authenticates
	// off {enc}'s signed tenant — see
	// terraformProviderArchiveHandler's doc in terraform.go for why. For
	// the same reason TenantRateLimit(deps) can't sit in front of it as
	// ordinary middleware (no principal exists until the handler decodes
	// {enc}); the handler calls checkTenantRateLimit itself instead.
	providersGroup.GET("/archive/:namespace/:type/:version/:os/:arch/:enc", terraformProviderArchiveHandler(deps))
	providersGroup.HEAD("/archive/:namespace/:type/:version/:os/:arch/:enc", terraformProviderArchiveHandler(deps))
	// Literal "shasums"/"signature" siblings of the :os param above, at
	// the same tree depth — registered after it, per the same
	// param-before-literal ordering rule as nuget's routes (see
	// router.go's own doc comment on gin's tree further down, and
	// terraformProviderVerificationFileHandler's doc for why one handler
	// covers both).
	providersGroup.GET("/archive/:namespace/:type/:version/shasums/:enc", terraformProviderVerificationFileHandler(deps))
	providersGroup.GET("/archive/:namespace/:type/:version/signature/:enc", terraformProviderVerificationFileHandler(deps))

	modulesGroup := engine.Group("/terraform/modules/v1")
	modulesGroup.GET("/:namespace/:name/:system/versions", withTerraformAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), terraformModuleVersionsHandler(deps))
	modulesGroup.GET("/:namespace/:name/:system/:version/download", withTerraformAuth(deps.Tokens, deps.PermissionResolver), TenantRateLimit(deps), terraformModuleDownloadMetaHandler(deps))
	// Not withTerraformAuth / TenantRateLimit — see the provider archive
	// route's comment above; same self-authenticating shape.
	modulesGroup.GET("/archive/:namespace/:name/:system/:version/:enc", terraformModuleArchiveHandler(deps))
	modulesGroup.HEAD("/archive/:namespace/:name/:system/:version/:enc", terraformModuleArchiveHandler(deps))

	// Admin API — RBAC-checked, bearer-only (not an ecosystem convention).
	// withAdminAuth/AdminTenantRateLimit are shared at the group level
	// since every admin route uses them; RequireAdminPermission still
	// varies per route (GET vs. mutating verbs need a different
	// permission on the same resource), so it stays a per-route
	// middleware rather than also moving to the group. Both are
	// admin-only variants of withAdminAuth/TenantRateLimit's
	// ecosystem-shared counterparts — see contributing/api.md §4 for
	// why the two can't be the same function: ecosystem adapter routes
	// must never see kurra's own APIError envelope.
	admin := engine.Group("/api/v1", withAdminAuth(deps.Tokens, deps.Sessions, deps.PermissionResolver), AdminTenantRateLimit(deps))

	// The caller's own identity — see meHandler's doc. No
	// RequireAdminPermission: every authenticated principal, any role,
	// needs this to render anything past sign-in.
	admin.GET("/me", meHandler(deps))
	// The deployment's own default blob store — see
	// DefaultStorageInfo's doc. Same "no RequireAdminPermission" posture
	// as /me above: deployment-wide, non-secret config.
	admin.GET("/storage", getDefaultStorageHandler(deps))
	// The full permission catalog — see listPermissionsHandler's doc.
	// Same "no RequireAdminPermission" posture as /me: available to any
	// authenticated principal, any role, any license tier (decision 9 in
	// the RBAC model review) — it's non-sensitive, and
	// the web console needs it even when FeatureCustomRoles isn't
	// licensed, to render the "these are the permissions you could
	// compose — upgrade to build your own roles" upsell panel.
	admin.GET("/permissions", listPermissionsHandler(deps))
	// The organizations the caller belongs to — see
	// listMyOrganizationsHandler's doc. Same "no RequireAdminPermission"
	// posture as /me/permissions above: it's a member-scoped view of the
	// caller's own memberships, not a privileged listing.
	admin.GET("/organizations", listMyOrganizationsHandler(deps))
	// Self-service personal tokens/sessions — the web console's Account
	// screen (avatar menu, not the sidebar; see me_self_service.go's
	// package doc). No RequireAdminPermission on any of these: every
	// authenticated principal, any role, manages their own tokens and
	// sessions without needing tokens:write/sessions:revoke, which only
	// admin holds today.
	admin.POST("/me/tokens", createMyTokenHandler(deps))
	admin.GET("/me/tokens", listMyTokensHandler(deps))
	admin.DELETE("/me/tokens/:token_id", revokeMyTokenHandler(deps))
	if deps.Sessions != nil {
		admin.GET("/me/sessions", listMySessionsHandler(deps))
		admin.DELETE("/me/sessions", revokeMyOtherSessionsHandler(deps))
		admin.DELETE("/me/sessions/:session_id", revokeMySessionHandler(deps))
	}
	// "+ Create organization" from the org/tenant switcher — see
	// createMyOrganizationOnboardingTokenHandler's doc.
	admin.POST("/me/organizations/onboarding-token", createMyOrganizationOnboardingTokenHandler(deps))
	// The caller's own recent activity — see listMyActivityHandler's
	// doc. Same "no RequireAdminPermission" posture as /me/tokens
	// above: every role gets to see their own activity, regardless of
	// whether they separately hold audit:read.
	admin.GET("/me/activity", listMyActivityHandler(deps))

	// Each RequireAdminPermission below uses the permission string 1.4's
	// audited catalog assigns this route (see
	// the RBAC model review).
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
	}
	tenants.POST("/tokens", RequireAdminPermission(rbac.PermissionTokensWrite), createTokenHandler(deps))
	tenants.GET("/tokens", RequireAdminPermission(rbac.PermissionTokensRead), listTokensHandler(deps))
	tenants.DELETE("/tokens/:token_id", RequireAdminPermission(rbac.PermissionTokensWrite), revokeTokenHandler(deps))
	tenants.GET("/usage", RequireAdminPermission(rbac.PermissionUsageRead), tenantUsageHandler(deps))

	// The tenant's own record (name/slug/max_upstreams/organization_id)
	// — distinct from the settings sub-resource below. Deletion is
	// org-scoped, not here — see orgs.DELETE("/tenants/:tenant_id") and
	// deleteOrgTenantHandler's doc.
	tenants.GET("", RequireAdminPermission(rbac.PermissionTenantsRead), getTenantHandler(deps))
	tenants.PUT("", RequireAdminPermission(rbac.PermissionTenantsWrite), updateTenantHandler(deps))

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

	// Tenant-configured OCI upstreams — CRUD only; dispatch is
	// hostname-based via NewHostRouter, not a route on this engine.
	tenants.POST("/upstreams", RequireAdminPermission(rbac.PermissionUpstreamsWrite), createUpstreamHandler(deps))
	tenants.GET("/upstreams", RequireAdminPermission(rbac.PermissionUpstreamsRead), listUpstreamsHandler(deps))
	tenants.DELETE("/upstreams/:upstream_id", RequireAdminPermission(rbac.PermissionUpstreamsWrite), deleteUpstreamHandler(deps))

	// Tenant-configured apt upstreams — CRUD only, same
	// rbac.PermissionUpstreamsRead/Write as OCI's own upstreams above (one
	// concept, applied to a second ecosystem). Dispatch is path-slug-based
	// on the existing /apt/*path route (apt.go's aptHandler), not a
	// separate engine the way OCI's hostname dispatch needs — see
	// the apt ecosystem design. Under its own "/apt-upstreams" prefix
	// to avoid colliding with OCI's "/upstreams" resource.
	tenants.POST("/apt-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsWrite), createAptUpstreamHandler(deps))
	tenants.GET("/apt-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsRead), listAptUpstreamsHandler(deps))
	tenants.DELETE("/apt-upstreams/:upstream_id", RequireAdminPermission(rbac.PermissionUpstreamsWrite), deleteAptUpstreamHandler(deps))

	// Tenant-configured Composer upstreams — CRUD only, same shape as
	// apt-upstreams immediately above (one concept, applied to a third
	// ecosystem). Dispatch is path-slug-based on the existing
	// /composer/*path route (composer.go's composerHandler), not a
	// separate engine. Under its own "/composer-upstreams" prefix to
	// avoid colliding with OCI's "/upstreams" resource.
	tenants.POST("/composer-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsWrite), createComposerUpstreamHandler(deps))
	tenants.GET("/composer-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsRead), listComposerUpstreamsHandler(deps))
	tenants.DELETE("/composer-upstreams/:upstream_id", RequireAdminPermission(rbac.PermissionUpstreamsWrite), deleteComposerUpstreamHandler(deps))

	// Tenant-configured RPM upstreams — CRUD only, same shape as
	// apt-upstreams/composer-upstreams above (one concept, applied to a
	// fourth ecosystem). Dispatch is path-slug-based on the existing
	// /rpm/*path route (rpm.go's rpmHandler), not a separate engine.
	// Under its own "/rpm-upstreams" prefix to avoid colliding with
	// OCI's "/upstreams" resource.
	tenants.POST("/rpm-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsWrite), createRPMUpstreamHandler(deps))
	tenants.GET("/rpm-upstreams", RequireAdminPermission(rbac.PermissionUpstreamsRead), listRPMUpstreamsHandler(deps))
	tenants.DELETE("/rpm-upstreams/:upstream_id", RequireAdminPermission(rbac.PermissionUpstreamsWrite), deleteRPMUpstreamHandler(deps))

	// Tenant-configured upstream credentials — outbound auth kurra
	// attaches to a fetch instead of always going anonymous. See
	// internal/credential and the architecture doc.
	tenants.POST("/credentials", RequireAdminPermission(rbac.PermissionCredentialsWrite), createCredentialHandler(deps))
	tenants.GET("/credentials", RequireAdminPermission(rbac.PermissionCredentialsRead), listCredentialsHandler(deps))
	tenants.DELETE("/credentials/:credential_id", RequireAdminPermission(rbac.PermissionCredentialsWrite), deleteCredentialHandler(deps))

	// Named upstream credentials that mirror registries reference — see
	// internal/upstreamcred. Same permissions as /credentials above.
	tenants.POST("/upstream-credentials", RequireAdminPermission(rbac.PermissionCredentialsWrite), createUpstreamCredentialHandler(deps))
	tenants.GET("/upstream-credentials", RequireAdminPermission(rbac.PermissionCredentialsRead), listUpstreamCredentialsHandler(deps))
	tenants.GET("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsRead), getUpstreamCredentialHandler(deps))
	tenants.PATCH("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsWrite), updateUpstreamCredentialHandler(deps))
	tenants.DELETE("/upstream-credentials/:upstream_credential_id", RequireAdminPermission(rbac.PermissionCredentialsWrite), deleteUpstreamCredentialHandler(deps))

	// A tenant's mirror and hosted registries — see internal/registries.
	// Reads use upstreams:read, the permission that gates listing a
	// tenant's upstreams; writes need registries:admin.
	tenants.POST("/registries", RequireAdminPermission(rbac.PermissionRegistriesAdmin), createRegistryHandler(deps))
	tenants.GET("/registries", RequireAdminPermission(rbac.PermissionUpstreamsRead), listRegistriesHandler(deps))
	tenants.GET("/registries/:registry_id", RequireAdminPermission(rbac.PermissionUpstreamsRead), getRegistryHandler(deps))
	tenants.PATCH("/registries/:registry_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), updateRegistryHandler(deps))
	tenants.DELETE("/registries/:registry_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), deleteRegistryHandler(deps))
	// Gin cannot route a ":restore" suffix after a path parameter, so the
	// lifecycle actions are sub-resources.
	tenants.POST("/registries/:registry_id/restore", RequireAdminPermission(rbac.PermissionRegistriesAdmin), restoreRegistryHandler(deps))
	tenants.POST("/registries/:registry_id/purge", RequireAdminPermission(rbac.PermissionRegistriesHardDelete), purgeRegistryHandler(deps))
	// Reserved names of a hosted registry, unique across the organization.
	tenants.GET("/registries/:registry_id/reservations", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listReservationsHandler(deps))
	tenants.POST("/registries/:registry_id/reservations", RequireAdminPermission(rbac.PermissionRegistriesAdmin), addReservationHandler(deps))
	tenants.DELETE("/registries/:registry_id/reservations/:reservation_id", RequireAdminPermission(rbac.PermissionRegistriesAdmin), removeReservationHandler(deps))
	// Public keys kurra verifies a hosted registry's signatures against.
	tenants.GET("/registries/:registry_id/signing-keys", RequireAdminPermission(rbac.PermissionRegistriesAdmin), listSigningKeysHandler(deps))
	tenants.POST("/registries/:registry_id/signing-keys", RequireAdminPermission(rbac.PermissionRegistriesAdmin), addSigningKeyHandler(deps))
	tenants.POST("/registries/:registry_id/signing-keys/:key_id/revoke", RequireAdminPermission(rbac.PermissionRegistriesAdmin), revokeSigningKeyHandler(deps))
	// Removal, restore and purge of a hosted npm registry's packages.
	tenants.POST("/registries/:registry_id/npm/remove", RequireAdminPermission(rbac.PermissionRegistriesAdmin), removeNpmHandler(deps))
	tenants.POST("/registries/:registry_id/npm/restore", RequireAdminPermission(rbac.PermissionRegistriesAdmin), restoreNpmHandler(deps))
	tenants.POST("/registries/:registry_id/npm/purge", RequireAdminPermission(rbac.PermissionRegistriesHardDelete), purgeNpmHandler(deps))
	// Permanent record of removed versions; read like the registry itself.
	tenants.GET("/registries/:registry_id/tombstones", RequireAdminPermission(rbac.PermissionUpstreamsRead), listTombstonesHandler(deps))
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
	// permission GET .../security/advisory-quarantine (registered via
	// enterprise/advisoryquarantine's own ExtendRoutes) already uses:
	// this is the same "why is this artifact flagged" admin persona, and
	// unlike that enterprise-only route, this one is OSS-tier and
	// ungated — raw advisory data has no kurra-side judgment or per-
	// tenant cost to compute.
	tenants.GET("/security/advisories", RequireAdminPermission(rbac.PermissionGovernanceRead), listSecurityAdvisoriesHandler(deps))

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
	tenants.GET("/oci-images/chart-metadata", RequireAdminPermission(rbac.PermissionOCIImagesRead), getOCIChartMetadataHandler(deps))

	// Tenant-hosted virtual Helm registries — CRUD + classic chart
	// catalog listing/upload — are an enterprise-only capability,
	// registered via ExtendRoutes below rather than inline here (see
	// enterprise/helmvirtual.RegisterAdminRoutes). The OCI (/v2/...) and
	// classic (/index.yaml, /charts/...) protocols themselves are
	// hostname-dispatched via NewHostRouter, same as mirror upstreams,
	// not routes on this engine either way.

	// Tenant-owned S3 bucket — cross-account, presigned. Singular
	// resource (PUT, like .../settings), not a POST-collection like
	// upstreams/credentials, since it's "the" bucket. See internal/bucket
	// and the architecture doc.
	tenants.PUT("/bucket", RequireAdminPermission(rbac.PermissionBucketWrite), putBucketHandler(deps))
	tenants.GET("/bucket", RequireAdminPermission(rbac.PermissionBucketRead), getBucketHandler(deps))
	tenants.DELETE("/bucket", RequireAdminPermission(rbac.PermissionBucketWrite), deleteBucketHandler(deps))
	tenants.POST("/bucket/test-connection", RequireAdminPermission(rbac.PermissionBucketRead), bucketTestConnectionHandler(deps))

	// Organization/tenant hierarchy — see internal/org and
	// the architecture doc. Organization creation itself stays
	// bootstrap-only, same as tenant creation was before organizations
	// existed — see cmd/kurra/main.go's bootstrap.
	orgs := admin.Group("/organizations/:org_id")
	// Every tenant in the organization — see listOrgTenantsHandler's doc
	// for how this differs from tenants/mine below.
	orgs.GET("/tenants", RequireAdminPermission(rbac.PermissionOrgTenantsRead), listOrgTenantsHandler(deps))
	orgs.POST("/tenants", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), createOrgTenantHandler(deps))
	// Renaming/deleting a tenant are the other half of that same
	// org-level lifecycle decision — see updateOrgTenantHandler/
	// deleteOrgTenantHandler's docs for why these aren't on
	// tenants.PUT("")/tenants.DELETE("") instead.
	orgs.PUT("/tenants/:tenant_id", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), updateOrgTenantHandler(deps))
	orgs.DELETE("/tenants/:tenant_id", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), deleteOrgTenantHandler(deps))
	// Every distinct person across the org's tenants, and granting one
	// of them access to a specific tenant — see listOrgMembersHandler/
	// grantOrgTenantMemberHandler's docs. Same org_tenants:* permission
	// tier as the tenant lifecycle routes just above: managing who's in
	// a tenant, from the org level, is part of managing that tenant.
	orgs.GET("/members", RequireAdminPermission(rbac.PermissionOrgTenantsRead), listOrgMembersHandler(deps))
	orgs.POST("/tenants/:tenant_id/members", RequireAdminPermission(rbac.PermissionOrgTenantsWrite), grantOrgTenantMemberHandler(deps))
	// The tenants of org_id the caller can switch into — see
	// listMyTenantsInOrgHandler's doc. No RequireAdminPermission: same
	// self-scoped-read posture as /organizations above.
	orgs.GET("/tenants/mine", listMyTenantsInOrgHandler(deps))
	orgs.GET("/settings", RequireAdminPermission(rbac.PermissionOrgSettingsRead), getOrgSettingsHandler(deps))
	orgs.PUT("/settings", RequireAdminPermission(rbac.PermissionOrgSettingsWrite), putOrgSettingsHandler(deps))
	orgs.GET("/entitlements", RequireAdminPermission(rbac.PermissionEntitlementsRead), getEntitlementsHandler(deps))
	// Organization-scoped audit trail (org rename/delete, org settings
	// updates — events with no single tenant) — the counterpart to
	// tenants.GET("/audit-events") above for what that route can never
	// surface. Same audit:read permission tier gates entry, sameOrg's own
	// OrgRoleOwner check inside the handler is the actual org-membership
	// gate, same two-layer posture as every other orgs.* route here.
	orgs.GET("/audit-events", RequireAdminPermission(rbac.PermissionAuditRead), listOrgAuditEventsHandler(deps))
	// The org-wide Activity feed: every tenant-scoped event across every
	// live tenant of the org, plus the org-level events above — see
	// listOrgActivityHandler's own doc for why this needs a separate
	// path from /audit-events rather than overloading it. Same two-layer
	// gate as every other orgs.* route here.
	orgs.GET("/activity", RequireAdminPermission(rbac.PermissionAuditRead), listOrgActivityHandler(deps))
	// CSV/NDJSON evidence download (both /audit-events/export and
	// /activity/export) is an enterprise-only capability — see
	// enterprise/auditexport, registered via ExtendRoutes below.
	// The organization's own record — distinct from the settings
	// sub-resource above.
	orgs.GET("", RequireAdminPermission(rbac.PermissionOrganizationsRead), getOrganizationHandler(deps))
	orgs.PUT("", RequireAdminPermission(rbac.PermissionOrganizationsWrite), updateOrganizationHandler(deps))
	orgs.DELETE("", RequireAdminPermission(rbac.PermissionOrganizationsWrite), deleteOrganizationHandler(deps))

	if deps.ExtendRoutes != nil {
		deps.ExtendRoutes(engine, admin, deps)
	}

	return engine
}
