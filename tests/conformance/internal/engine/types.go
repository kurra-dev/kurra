// Package engine runs ecosystem-agnostic conformance scenarios against real
// package-manager CLIs. Everything ecosystem-specific lives behind Adapter.
package engine

import (
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// T is the part of testing.TB the engine needs, so scenarios run under both
// `go test` and the conformance CLI's own runner.
type T interface {
	Helper()
	Logf(format string, args ...any)
	Errorf(format string, args ...any)
	FailNow()
}

// Op is a logical client operation; adapters map it to a command line.
type Op string

const (
	// OpInstall installs a fixture into a fresh project.
	OpInstall Op = "install"
	// OpView reads a fixture's metadata without installing it.
	OpView Op = "view"
	// OpCI installs from a lockfile produced by a prior install.
	OpCI Op = "ci"
	// OpRepointLockfile rewrites the project's lockfile so its download URLs
	// name the public registry instead of the proxy, as a lockfile written
	// against the public registry would.
	OpRepointLockfile Op = "repoint-lockfile"
	// OpAudit asks the registry for known vulnerabilities of what is
	// installed.
	OpAudit Op = "audit"
	// OpPing checks that the registry answers.
	OpPing Op = "ping"
	// OpPublish publishes the Ref's package, with the Ref's Marker as its
	// content, to the client's registry.
	OpPublish Op = "publish"
	// OpUnpublish removes the Ref's package from the client's registry.
	OpUnpublish Op = "unpublish"
)

// Fixture names a logical test package every adapter can provide.
type Fixture string

const (
	// FixtureSimple is a package with no dependencies.
	FixtureSimple Fixture = "simple"
	// FixtureTransitive depends on FixtureSimple and FixtureScoped.
	FixtureTransitive Fixture = "transitive"
	// FixtureScoped is a namespaced/scoped package.
	FixtureScoped Fixture = "scoped"
	// FixtureLarge is a multi-megabyte package.
	FixtureLarge Fixture = "large"
	// FixtureBadIntegrity advertises a digest that does not match its bytes.
	FixtureBadIntegrity Fixture = "bad-integrity"
	// FixtureBadAttestation publishes a build attestation that does not
	// verify.
	FixtureBadAttestation Fixture = "bad-attestation"
	// FixtureAttested publishes a build attestation made by the suite's own
	// Sigstore: it verifies against the trust root an organization sets with
	// sigstoretest, and against Sigstore's public instance it does not.
	FixtureAttested Fixture = "attested"
	// FixtureSigned carries a signature that verifies.
	FixtureSigned Fixture = "signed"
	// FixtureBadSignature carries a signature that does not verify.
	FixtureBadSignature Fixture = "bad-signature"
	// FixtureBundleSigned carries a signature in cosign's bundle format, attached
	// as an OCI referrer and made with the key the registry is given (see
	// CapReferrerSignature).
	FixtureBundleSigned Fixture = "bundle-signed"
	// FixtureBundleWrongKey carries a bundle made with a key the registry is
	// never given.
	FixtureBundleWrongKey Fixture = "bundle-wrong-key"
	// FixtureBundleAttested carries a keyless signature in cosign's bundle
	// format, attached as a referrer and made by the suite's own Sigstore: it
	// verifies against the trust root an organization sets, and against
	// Sigstore's public instance it does not.
	FixtureBundleAttested Fixture = "bundle-attested"
	// FixtureNotationSigned carries a Notation signature, attached as an OCI
	// referrer and made by a signer whose CA the registry is given (see
	// CapNotationSignature).
	FixtureNotationSigned Fixture = "notation-signed"
	// FixtureNotationOther carries a Notation signature by a signer whose CA the
	// registry is never given.
	FixtureNotationOther Fixture = "notation-other"
	// FixtureIndexSigned carries no signature of its own, in a repository whose
	// signed index lists it (see CapIndexVouches).
	FixtureIndexSigned Fixture = "index-signed"
	// FixtureMissing does not exist upstream.
	FixtureMissing Fixture = "missing"
	// FixtureFresh is a package version published about an hour ago.
	FixtureFresh Fixture = "fresh"
	// FixtureAged is a package version published about three days ago.
	FixtureAged Fixture = "aged"
	// FixtureMultiVersion has an old version and a fresh latest version.
	FixtureMultiVersion Fixture = "multi-version"
	// FixtureNoReleaseTime is a package whose metadata carries no
	// publication dates.
	FixtureNoReleaseTime Fixture = "no-release-time"
	// FixturePublished is a package that exists nowhere until a scenario
	// publishes it (OpPublish) to a hosted registry.
	FixturePublished Fixture = "published"
	// FixturePublishedAttested is a FixturePublished whose publish carries a
	// build attestation made by the Authority a registry is given as its trust
	// root, naming the package's own bytes.
	FixturePublishedAttested Fixture = "published-attested"
	// FixturePublishedBadAttestation is a FixturePublished whose publish carries
	// a build attestation made by an Authority no registry trusts.
	FixturePublishedBadAttestation Fixture = "published-bad-attestation"
	// FixturePublishedSigned is a FixturePublished whose publish carries a
	// signature by the key HostedSigner gives.
	FixturePublishedSigned Fixture = "published-signed"
	// FixturePublishedBadSignature is a FixturePublished whose publish carries
	// a signature by that key over other bytes than the file's.
	FixturePublishedBadSignature Fixture = "published-bad-signature"
	// FixtureLookalike has a name one edit from a very popular package.
	// Unlike every other fixture its name is not scenario-specific.
	FixtureLookalike Fixture = "lookalike"
	// FixtureNearLookalike has a name two edits from a popular package.
	FixtureNearLookalike Fixture = "near-lookalike"
	// FixtureUnrelatedName shares only a prefix with a popular package.
	FixtureUnrelatedName Fixture = "unrelated-name"
)

// Capability is an optional feature a scenario needs; an adapter that lacks
// it has the scenario skipped rather than failed.
type Capability string

const (
	// CapAuth means the client can present a registry token.
	CapAuth Capability = "auth"
	// CapScoped means the ecosystem has scoped/namespaced packages.
	CapScoped Capability = "scoped"
	// CapLockfile means the client writes and honours a lockfile.
	CapLockfile Capability = "lockfile"
	// CapDenialAsNotFound means a mirror answers a name a hosted registry
	// reserves with 404, the only status the client takes as "not in this
	// source", instead of 403.
	CapDenialAsNotFound Capability = "denial-as-not-found"
	// CapWholeNameOverrides means a mirror's governance override names the
	// whole package, never one version: the client pulls by digest as well as
	// by tag, so a version-scoped one is refused when set.
	CapWholeNameOverrides Capability = "whole-name-overrides"
	// CapSignedPackage means the fixture can serve a package whose signature
	// verifies (FixtureSigned).
	CapSignedPackage Capability = "signed-package"
	// CapNameJudgedOnFiles means a package's name is judged (its reputation, a
	// reservation) when a file is asked for, and a listing that names the
	// package is served, with a reserved name left out.
	CapNameJudgedOnFiles Capability = "name-judged-on-files"
	// CapVerifiesBeforeStoring means kurra checks a file's signature before it
	// stores it, whatever the signature policy, and answers 502 when the check
	// fails.
	CapVerifiesBeforeStoring Capability = "verifies-before-storing"
	// CapHostedSignature means a signature published beside a file is checked
	// against the keys registered on the hosted registry when the version is
	// committed, not when the file arrives.
	CapHostedSignature Capability = "hosted-signature"
	// CapHostedAttestation means a build attestation published with a package
	// is verified against the organization's trust root, and the registry's
	// attestations setting decides what one that is bad or missing does.
	CapHostedAttestation Capability = "hosted-attestation"
	// CapTokenChallenge means the client answers a 401 challenge at a token
	// endpoint, not by repeating the request.
	CapTokenChallenge Capability = "token-challenge"
	// CapUpstreamRefusalAs403 means kurra answers an upstream's 401 or 403 with
	// its own 403, naming the credential, rather than a 502.
	CapUpstreamRefusalAs403 Capability = "upstream-refusal-as-403"
	// CapNoRevalidation means kurra fetches a package's live-proxied metadata
	// afresh each time rather than revalidating it with the upstream.
	CapNoRevalidation Capability = "no-revalidation"
	// CapLiveIndex means the listing a client resolves names from is the
	// upstream's, fetched live and never kept, so no install works while the
	// upstream is unreachable.
	CapLiveIndex Capability = "live-index"
	// CapLicenseFromFile means a package's license is read from the package
	// file itself, so the file is fetched before a license policy can refuse
	// it, and a policy only reaches files read while it was set.
	CapLicenseFromFile Capability = "license-from-file"
	// CapIndexSignature means the registry signs the package index and kurra
	// checks it, so a package of an index that does not match its signature is
	// refused whatever its own signature says.
	CapIndexSignature Capability = "index-signature"
	// CapIndexVouches means a verified index also stands for a package that
	// carries no signature of its own.
	CapIndexVouches Capability = "index-vouches"
	// CapUnsignedPackage means the fixture can serve a package nothing signs
	// and a client installs; a protocol that requires a signature has none.
	CapUnsignedPackage Capability = "unsigned-package"
	// CapBadSignature means the fixture can serve a package whose signature
	// does not verify (FixtureBadSignature).
	CapBadSignature Capability = "bad-signature"
	// CapExactReservations means a reservation names one exact package, is
	// refused when a mirror's upstream serves that name, and takes an
	// override. Elsewhere a reservation covers a prefix or a vendor.
	CapExactReservations Capability = "exact-reservations"
	// CapAttestation means the build attestation policy governs the
	// ecosystem's mirrors.
	CapAttestation Capability = "attestation"
	// CapBadAttestation means the fixture can publish an attestation that
	// does not verify (FixtureBadAttestation).
	CapBadAttestation Capability = "bad-attestation"
	// CapOrgTrustRoot means the mirror verifies a build attestation against
	// the trust root the organization sets, as well as Sigstore's public
	// instance (FixtureAttested).
	CapOrgTrustRoot Capability = "org-trust-root"
	// CapRegistrySignature means the registry signature policy governs the
	// ecosystem's mirrors.
	CapRegistrySignature Capability = "registry-signature"
	// CapReferrerSignature means the mirror finds a signature attached to an
	// image as an OCI referrer, in cosign's bundle format
	// (FixtureBundleSigned, FixtureBundleWrongKey, FixtureBundleAttested).
	CapReferrerSignature Capability = "referrer-signature"
	// CapNotationSignature means the mirror checks a Notation signature attached
	// to an image as an OCI referrer against the certificates registered on it
	// (FixtureNotationSigned, FixtureNotationOther).
	CapNotationSignature Capability = "notation-signature"
	// CapLicense means kurra can read a package's license for the ecosystem,
	// from the registry's metadata or deps.dev, so a license policy applies.
	CapLicense Capability = "license"
	// CapHeadArtifact means kurra answers a HEAD request for an artifact.
	CapHeadArtifact Capability = "head-artifact"
	// CapLockfileURLs means the lockfile records where artifacts were
	// downloaded from.
	CapLockfileURLs Capability = "lockfile-urls"
	// CapLockfileRepoint means a lockfile can be rewritten to name the public
	// registry (OpRepointLockfile) and the client still installs.
	CapLockfileRepoint Capability = "lockfile-repoint"
	// CapUnpublish means a published version can be removed so it no longer
	// installs (OpUnpublish).
	CapUnpublish Capability = "unpublish"
	// CapIntegrity means the client verifies a published digest.
	CapIntegrity Capability = "integrity"
	// CapView means the client can read metadata without installing.
	CapView Capability = "view"
	// CapReleaseTime means the registry protocol publishes release dates, so
	// age policies apply and the FixtureFresh/Aged/MultiVersion/NoReleaseTime
	// fixtures exist.
	CapReleaseTime Capability = "release-time"
	// CapPublisherReleaseTime means the release dates are stated by the
	// publisher or builder, so kurra also counts the minimum age from when the
	// registry first saw a version. Needs CapReleaseTime.
	CapPublisherReleaseTime Capability = "publisher-release-time"
	// CapAuthBasic means the client can present its token as Basic
	// credentials (AuthBasicPair and AuthBasicSplit).
	CapAuthBasic Capability = "auth-basic"
	// CapAudit means the client can ask the registry for vulnerability
	// reports (OpAudit).
	CapAudit Capability = "audit"
	// CapPing means the client has a registry connectivity check (OpPing).
	CapPing Capability = "ping"
	// CapPublish means the client can publish and unpublish packages
	// (OpPublish, OpUnpublish) and the FixturePublished fixture exists.
	CapPublish Capability = "publish"
	// CapTyposquat means the lookalike fixtures exist for the ecosystem's
	// package-name space.
	CapTyposquat Capability = "typosquat"
	// CapListingMarker means a package's listing can mark a version kurra
	// refuses, with the reason, and the client prefers another version.
	CapListingMarker Capability = "listing-marker"
	// CapAuthChallenge means the client first asks the registry for its
	// configuration without a token and is answered 401 before it sends one.
	CapAuthChallenge Capability = "auth-challenge"
	// CapRetries429 means the client retries a request that was answered 429.
	CapRetries429 Capability = "retries-429"
	// CapFallsBack means that when a lookup fails the client does not repeat
	// the request: it tries a different endpoint, or gives up.
	CapFallsBack Capability = "falls-back"
	// CapRepeatsLookups means the client asks for a module that does not
	// exist more than once while it works out where the module path ends.
	CapRepeatsLookups Capability = "repeats-lookups"
	// CapImmutableVersions means a pinned version's files never change once
	// published, so kurra serves them from its cache without asking the
	// upstream again.
	CapImmutableVersions Capability = "immutable-versions"
	// CapMutableVersions means a version label (an image tag) can be pointed at
	// new content, so publishing it again with other content is not refused.
	CapMutableVersions Capability = "mutable-versions"
	// CapThrottleAs503 means kurra answers a download its upstream rate-limited
	// with 503 and Retry-After, which the client retries, rather than 429.
	CapThrottleAs503 Capability = "throttle-as-503"
	// CapVersionFromMetadata means a download's version is learned from the
	// package's metadata, which kurra may revalidate with the upstream before it
	// applies a rule that names a version.
	CapVersionFromMetadata Capability = "version-from-metadata"
	// CapUpstreamRefusalStatus means kurra answers an upstream's 401 or 403
	// with a client error the client does not retry, rather than a 502.
	CapUpstreamRefusalStatus Capability = "upstream-refusal-status"
	// CapValidatesMetadata means kurra refuses to pass on package metadata
	// that does not parse, instead of leaving it to the client.
	CapValidatesMetadata Capability = "validates-metadata"
	// CapMetadataURLs means a package's metadata lists the URLs its
	// artifacts download from, which kurra rewrites to its own.
	CapMetadataURLs Capability = "metadata-urls"
	// CapAdvisory means the fixture can report advisories for the
	// ecosystem's packages (the advisory scenarios configure them).
	CapAdvisory Capability = "advisory"
	// CapRedirectDelivery means artifact downloads can be redirected to the
	// storage medium and the client follows the redirect.
	CapRedirectDelivery Capability = "redirect-delivery"
)

// Resource is one package's requests as they reach the proxy, relative to
// the registry's path prefix.
type Resource struct {
	Metadata string
	// Listing is the live-proxied document that names a package's versions,
	// when it is not the Metadata a client asks for first (Go reads a
	// version's .info before it reads the list).
	Listing  string
	Artifact string
	// Manifest is the file the policies about a version judge when it is not
	// the Artifact: the manifest of an image whose layer is the artifact.
	Manifest string
	// UpstreamArtifact is the artifact's path at the upstream when it is not
	// the path the client asks the proxy for.
	UpstreamArtifact string
	// Publish is the path a publish of this package is sent to and
	// PublishStatus the status that answers it; both are set only for the
	// published fixture.
	Publish       string
	PublishStatus int
	// PublishMethod is the HTTP method of a publish; empty is PUT.
	PublishMethod string
	// PublishAdmin means Publish is a path on the admin API rather than under
	// the registry's prefix, as for a registry whose packages are uploaded and
	// not published by a client. {tenant} and {registry} in it stand for their
	// ids.
	PublishAdmin bool
	// URLs is the document that names the download URLs a hosted registry
	// serves, when it is not Metadata (Cargo keeps them in config.json).
	URLs string
	// Entry is the path that answers for this package alone, when Metadata is a
	// listing of the whole repository that is served whatever it holds (a chart
	// repository's index.yaml). A package that is absent or refused shows there.
	Entry string
}

// EntryPath is the path whose answer shows whether the package is there.
func (r Resource) EntryPath() string {
	if r.Entry != "" {
		return r.Entry
	}
	return r.Metadata
}

// UpstreamPath is where the artifact is at the upstream.
func (r Resource) UpstreamPath() string {
	if r.UpstreamArtifact != "" {
		return r.UpstreamArtifact
	}
	return r.Artifact
}

// URLDocument is the path of the document that names where artifacts are
// downloaded from.
func (r Resource) URLDocument() string {
	if r.URLs != "" {
		return r.URLs
	}
	return r.Metadata
}

// Ref is a concrete package an adapter resolved a Fixture to.
type Ref struct {
	Fixture Fixture
	// Name is the package name, unique to the scenario.
	Name string
	// HostedName and HostedEcosystem are the name and ecosystem the catalog
	// gives the package once it is published to a hosted registry, when they
	// are not Name and the mirror's ecosystem.
	HostedName, HostedEcosystem string
	// Version is the version Spec installs, as the catalog records it; empty
	// when Spec names none.
	Version string
	// Spec is what the client is asked to install, e.g. "conf-simple@1.0.0".
	Spec string
	// Resources are every package fetched when Spec is installed,
	// dependencies included.
	Resources []Resource
	// Marker is content a correctly installed package contains (the adapter
	// knows where); empty for packages that never install.
	Marker string
	// Releases lists the versions of a multi-version package, oldest first.
	Releases []Release
}

// Release is one version of a multi-version Ref.
type Release struct {
	Version  string
	Marker   string
	Artifact string
	// Fresh marks a version published recently enough for a minimum-age
	// policy to hold back.
	Fresh bool
}

// At narrows the Ref to one release: the spec pins its version, and the
// artifact and marker are that release's.
func (r Ref) At(rel Release) Ref {
	meta := ""
	if len(r.Resources) > 0 {
		meta = r.Resources[0].Metadata
	}
	r.Spec = r.Name + "@" + rel.Version
	r.Version = rel.Version
	r.Marker = rel.Marker
	r.Resources = []Resource{{Metadata: meta, Artifact: rel.Artifact}}
	r.Releases = nil
	return r
}

// ClientSpec is one client at one version.
type ClientSpec struct {
	Ecosystem string
	Client    string
	Version   string
	Image     string
	// Build, when set, names a directory under images/ whose Dockerfile
	// builds Image from the official image, adding what scenarios run in the
	// client (such as curl).
	Build string
}

// ID is a stable identifier such as "npm/11".
func (c ClientSpec) ID() string { return c.Client + "/" + c.Version }

// File is placed into the client container before it starts.
type File struct {
	Path    string
	Content []byte
	Mode    int64
}

// ClientSetup is everything a client container needs to talk to the proxy.
type ClientSetup struct {
	Env     map[string]string
	Files   []File
	Workdir string
}

// ClientEnv describes the proxy as the client should see it.
type ClientEnv struct {
	// RegistryURL is the registry's client-facing URL, with trailing slash.
	RegistryURL string
	// Host is the proxy's host:port.
	Host string
	Slug string
	// Token is empty for an unauthenticated client.
	Token string
	// AuthStyle is how the client presents the token: AuthBearer (the
	// default) or one of the Basic forms.
	AuthStyle AuthStyle
	CAPath    string
	// AdminURL is the admin API of the client's tenant, without a trailing
	// slash, and RegistryID the registry the client is pointed at: what a
	// package is uploaded with where a client has no command to publish one.
	AdminURL   string
	RegistryID string
}

// BasicUser is the user name Basic auth styles send; kurra takes the
// password as the token and ignores the user.
const BasicUser = "conformance"

// AuthStyle is a way for a client to present a registry token.
type AuthStyle string

const (
	// AuthBearer sends the token as a bearer credential.
	AuthBearer AuthStyle = ""
	// AuthBasicPair sends "user:token" as one Basic credential (npm's _auth).
	AuthBasicPair AuthStyle = "basic-pair"
	// AuthBasicSplit configures a username and a separate password, which
	// the client combines into a Basic credential (npm's username and
	// _password).
	AuthBasicSplit AuthStyle = "basic-split"
)

// Command is a process to run in the client container.
type Command struct {
	Argv    []string
	Env     map[string]string
	Timeout time.Duration
}

// Presence is what the filesystem shows about an installed package.
type Presence string

const (
	// Absent means nothing of the package is on disk.
	Absent Presence = "absent"
	// Intact means the package is fully installed.
	Intact Presence = "intact"
	// Partial means some, but not all, of the package is on disk.
	Partial Presence = "partial"
)

// Adapter is the seam between the generic engine and one ecosystem.
type Adapter interface {
	Name() string
	Clients() []ClientSpec
	// Mirror names the kurra ecosystem and the permission a pull token needs.
	Mirror() (ecosystem, pullPermission string)
	// Prefix is the proxy path prefix of a registry, e.g. "/npm/<slug>".
	Prefix(slug string) string
	// FixtureMode names the upstream protocol the fixture speaks for this
	// ecosystem (the fixture binary's -mode).
	FixtureMode() string
	// DirectHosts are the real registry hostnames the canary impersonates; a
	// request to any of them means the client bypassed the proxy.
	DirectHosts() []string
	Supports(c Capability) bool
	// Fixture resolves f to concrete packages whose names carry tag, so a
	// scenario's packages are its own.
	Fixture(f Fixture, tag string) (Ref, bool)
	Setup(env ClientEnv) ClientSetup
	// Command returns the command for op on ref.
	Command(op Op, ref Ref) Command
	// DirectCommand is op aimed at the real public registry instead of the
	// proxy, used only to prove the canary catches a bypass.
	DirectCommand(op Op, ref Ref) Command
	// Probe returns a command that prints a Presence for ref.
	Probe(ref Ref) Command
	// Version returns a command whose stdout starts with the client version.
	Version() Command
	// ProjectFiles lists the files a project accumulates that carry its
	// resolution between clients, such as a manifest and a lockfile.
	ProjectFiles() []string
}

// HTTPAuthorizer is implemented by an adapter whose registry reads the token
// from the Authorization header in a form other than "Bearer <token>"; it
// returns the header's value for the raw requests scenarios make.
type HTTPAuthorizer interface {
	Authorization(token string) string
}

// MirrorSettings is implemented by an adapter whose mirrors are created with
// settings of their own, such as the OCI view of a Helm registry.
type MirrorSettings interface {
	MirrorSettings() map[string]any
}

// MirrorSettingsOf returns the settings a's mirrors are created with, or nil.
func MirrorSettingsOf(a Adapter) map[string]any {
	if m, ok := a.(MirrorSettings); ok {
		return m.MirrorSettings()
	}
	return nil
}

// FixturePreparer is implemented by an adapter whose fixture needs something
// of the scenario's registry first, such as a signing key registered on it.
// PrepareFixture runs the first time a scenario asks for the fixture; c.Once
// runs a step once for the whole scenario.
type FixturePreparer interface {
	PrepareFixture(c *Ctx, f Fixture)
}

// HostedPreparer is implemented by an adapter whose hosted registry needs
// something before a package is uploaded to it, such as the key the upload is
// verified against. PrepareHosted runs when a scenario creates the hosted
// registry, with its id.
type HostedPreparer interface {
	PrepareHosted(c *Ctx, registryID string)
}

// HostedSigner is implemented by an adapter that can publish a signed package
// to a hosted registry: HostedSigningKey is the armored OpenPGP public key the
// registry is given to check the signatures against.
type HostedSigner interface {
	HostedSigningKey() string
}

// ArtifactResolver is implemented by an adapter whose artifact URLs carry a
// token issued in a download answer, so the path a Resource names ends in a
// "*" standing for it. ResolveArtifact asks for the answer and returns the
// path to request.
type ArtifactResolver interface {
	ResolveArtifact(c *Ctx, pattern string) (string, error)
}

// HostAddressed is implemented by an adapter whose registries are addressed
// by hostname (<slug>.<base domain>), as Terraform's and OCI's are, rather
// than by a path under kurra's own host. Its Prefix is empty.
type HostAddressed interface {
	HostAddressed() bool
}

// ReservationNamer is implemented by an adapter whose registry reserves
// something other than a whole package name (a vendor, say); it returns the
// reservation pattern that covers the named package.
type ReservationNamer interface {
	ReservationPattern(name string) string
}

// OSVSourced is implemented by an adapter whose ecosystem's advisories kurra
// reads from its OSV database, not from the registry; it returns OSV's name
// for the ecosystem ("crates.io", "NuGet").
type OSVSourced interface {
	OSVEcosystem() string
}

// UpstreamURLer is implemented by an adapter whose mirrors are not pointed at
// the fixture's base URL but at a document under it, such as NuGet's service
// index.
type UpstreamURLer interface {
	UpstreamURL(fixtureURL string) string
}

// PublicFixturer is implemented by an adapter whose fixture paths depend on
// the upstream being the public hostname, such as PyPI's file paths, which
// carry the origin of the file.
type PublicFixturer interface {
	PublicFixture(f Fixture, tag string) (Ref, bool)
}

// PublicHoster is implemented by an adapter whose registry has a public
// hostname kurra treats specially (and so runs checks reserved for the real
// public registry against); only npm has one.
type PublicHoster interface {
	PublicHost() string
}

// Observed is what a Run saw on the wire.
type Observed struct {
	Proxy    []trace.Event
	Upstream []trace.Event
	Canary   []trace.Event
	// Storage is what reached the object store through the storage proxy:
	// a client following a presigned redirect.
	Storage []trace.Event
	// Egress is what kurra itself sent to real registry hostnames (caught by
	// the canary, but not a client bypass).
	Egress []trace.Event
}
