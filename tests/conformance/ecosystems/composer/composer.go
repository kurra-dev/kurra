// Package composer adapts the Composer CLI to the conformance engine.
package composer

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the Composer ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work/app"
	home    = "/work/composer-home"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "composer" }

// Clients implements engine.Adapter. The client is Composer 2, on the official
// image plus curl.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "composer", Client: "composer", Version: "2", Image: "kurra-conformance-php:2", Build: "php"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "composer", perm.ComposerPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/composer/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "composer" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "Packagist" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"repo.packagist.org", "packagist.org", "codeload.github.com"}
}

// Authorization implements engine.HTTPAuthorizer: Composer answers a 401 with
// HTTP Basic credentials, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// Supports implements engine.Adapter. Packages reach a hosted Composer
// registry through the admin API, not a Composer command, so publish is not
// driven here.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapLicense,
		engine.CapLockfile, engine.CapLockfileURLs, engine.CapMetadataURLs, engine.CapRedirectDelivery,
		engine.CapReleaseTime, engine.CapThrottleAs503, engine.CapTyposquat, engine.CapVersionFromMetadata:
		return true
	}
	return false
}

// resource is the requests made for one package version. The provider
// document is what Composer reads to pick a version; the archive is fetched
// from the dist URL the document names, which kurra serves under dists/.
func resource(name, version string) engine.Resource {
	return engine.Resource{
		Metadata:         "/p2/" + name + ".json",
		Artifact:         "/dists/" + name + "/" + reference(name, version) + ".zip",
		UpstreamArtifact: fmt.Sprintf("/zip/%s/%s.zip", name, version),
	}
}

// reference is the dist reference the fixture gives a version.
func reference(name, version string) string { return fixture.ComposerReference(name, version) }

// ReservationPattern implements engine.ReservationNamer: a Composer
// reservation covers a vendor.
func (Adapter) ReservationPattern(name string) string {
	vendor, _, _ := strings.Cut(name, "/")
	return vendor
}

// PublicHost implements engine.PublicHoster: kurra reads a package's license
// from Packagist's own metadata.
func (Adapter) PublicHost() string { return "repo.packagist.org" }

// PublicFixture implements engine.PublicFixturer: the paths are the same
// against the public host.
func (a Adapter) PublicFixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	return a.fixtures(f, tag)
}

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(name string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   "1.0.0",
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{resource(name, "1.0.0")},
			Marker:    fixture.ComposerMarker(name, "1.0.0"),
		}
	}
	// A scenario's copy of a package sits under a vendor of its own.
	vendor := "conf-" + tag
	single := func(base string) engine.Ref { return ref(vendor + "/" + base) }
	switch f {
	case engine.FixtureLookalike:
		return ref("symfony/consol"), true
	case engine.FixtureNearLookalike:
		return ref("symfonyy/consol"), true
	case engine.FixtureUnrelatedName:
		return ref("symfony/console-ui"), true
	case engine.FixtureSimple:
		return single("simple"), true
	case engine.FixtureLarge:
		return ref("conf-b-" + tag + "/large"), true
	case engine.FixtureBadIntegrity:
		return single("invalid-integrity"), true
	case engine.FixtureFresh:
		return single("fresh"), true
	case engine.FixtureAged:
		return single("aged"), true
	case engine.FixtureNoReleaseTime:
		return single("notime"), true
	case engine.FixtureTransitive:
		r := single("transitive")
		r.Resources = append(r.Resources, resource(vendor+"/simple", "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		name := vendor + "/versions"
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   fixture.ComposerMarker(name, v),
				Artifact: resource(name, v).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0").Metadata}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		name := vendor + "/missing"
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0").Metadata}},
		}, true
	}
	return engine.Ref{}, false
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	repo := strings.TrimSuffix(env.RegistryURL, "/")
	host, _ := url.Parse(env.RegistryURL)
	vars := map[string]string{
		"COMPOSER_HOME":            home,
		"COMPOSER_CACHE_DIR":       "/work/composer-cache",
		"COMPOSER_ALLOW_SUPERUSER": "1",
		"COMPOSER_NO_INTERACTION":  "1",
		"COMPOSER_DISABLE_NETWORK": "",
		"NO_COLOR":                 "1",
		"KURRA_COMPOSER_REPO":      repo,
		"KURRA_COMPOSER_CAFILE":    env.CAPath,
	}
	if env.Token != "" {
		basic := map[string]string{"username": engine.BasicUser, "password": env.Token}
		vars["COMPOSER_AUTH"] = fmt.Sprintf(`{"http-basic":{%q:{"username":%q,"password":%q},%q:{"username":%q,"password":%q}}}`,
			host.Hostname(), basic["username"], basic["password"], host.Host, basic["username"], basic["password"])
	}
	delete(vars, "COMPOSER_DISABLE_NETWORK")
	return engine.ClientSetup{Workdir: "/work", Env: vars}
}

// splitSpec splits "name@version"; an unpinned spec means any version.
func splitSpec(spec string) (name, version string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return name, version
	}
	return spec, ""
}

// require adds one package from repo (a shell word) to the app, creating its
// composer.json on the first.
func require(repo, cafile, name, version string) string {
	spec := name
	if version != "" {
		spec += ":" + version
	}
	return fmt.Sprintf(`set -e
mkdir -p %[1]s && cd %[1]s
[ -f composer.json ] || printf '{"repositories":[{"type":"composer","url":"%%s"},{"packagist.org":false}],"config":{"cafile":"%%s","audit":{"block-insecure":false},"secure-http":true},"minimum-stability":"stable"}\n' %[2]s %[3]s > composer.json
composer require --no-progress --no-audit %[4]q`, workdir, repo, cafile, spec)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpCI:
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf("set -e; cd %s; rm -rf vendor; composer install --no-progress", workdir)}, Timeout: 5 * time.Minute}
	default:
		return engine.Command{Argv: []string{"sh", "-c", require(`"$KURRA_COMPOSER_REPO"`, `"$KURRA_COMPOSER_CAFILE"`, name, version)}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same install, from Packagist.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	script := fmt.Sprintf(`set -e
mkdir -p %[1]s && cd %[1]s
printf '{"require":{%[2]q:%[3]q},"config":{"cafile":"%%s"}}\n' "$KURRA_COMPOSER_CAFILE" > composer.json
composer update --no-progress --no-audit`, workdir, name, orStar(version))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

func orStar(version string) string {
	if version == "" {
		return "*"
	}
	return version
}

// Probe implements engine.Adapter.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, _ := splitSpec(ref.Spec)
	dir := workdir + "/vendor/" + name
	script := fmt.Sprintf(`d=%q
if [ ! -e "$d" ]; then echo absent
elif [ -f "$d/composer.json" ] && grep -qF %q "$d/src/MARKER" 2>/dev/null; then echo intact
else echo partial; fi`, dir, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{workdir + "/composer.json", workdir + "/composer.lock"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "composer --version --no-ansi | cut -d' ' -f3"}, Timeout: 60 * time.Second}
}
