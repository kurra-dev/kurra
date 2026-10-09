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
	// CapIntegrity means the client verifies a published digest.
	CapIntegrity Capability = "integrity"
	// CapView means the client can read metadata without installing.
	CapView Capability = "view"
	// CapReleaseTime means the registry protocol publishes release dates, so
	// age policies apply and the FixtureFresh/Aged/MultiVersion/NoReleaseTime
	// fixtures exist.
	CapReleaseTime Capability = "release-time"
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
	// CapRedirectDelivery means artifact downloads can be redirected to the
	// storage medium and the client follows the redirect.
	CapRedirectDelivery Capability = "redirect-delivery"
)

// Resource is one package's requests as they reach the proxy, relative to
// the registry's path prefix.
type Resource struct {
	Metadata string
	Artifact string
}

// Ref is a concrete package an adapter resolved a Fixture to.
type Ref struct {
	Fixture Fixture
	// Name is the package name, unique to the scenario.
	Name string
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
