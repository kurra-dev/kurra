// Package rubygems adapts gem and Bundler to the conformance engine.
package rubygems

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the RubyGems ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const workdir = "/work"

// Name implements engine.Adapter.
func (Adapter) Name() string { return "rubygems" }

// Clients implements engine.Adapter. The clients are gem and Bundler on the
// current Ruby.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "rubygems", Client: "bundler", Version: "3.3", Image: "kurra-conformance-ruby:3.3", Build: "ruby"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "rubygems", perm.RubyGemsPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/rubygems/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "rubygems" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "RubyGems" }

// PublicHost implements engine.PublicHoster: kurra runs its attestation check
// for gems of rubygems.org.
func (Adapter) PublicHost() string { return "rubygems.org" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"rubygems.org", "index.rubygems.org", "api.rubygems.org"}
}

// Authorization implements engine.HTTPAuthorizer: Bundler sends a source's
// credentials as HTTP Basic, with the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// Supports implements engine.Adapter.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAttestation, engine.CapAuth, engine.CapBadAttestation, engine.CapFallsBack, engine.CapIntegrity,
		engine.CapLicense, engine.CapLockfile, engine.CapLockfileURLs,
		engine.CapPublish, engine.CapRedirectDelivery, engine.CapReleaseTime, engine.CapTyposquat, engine.CapUnpublish,
		engine.CapUpstreamRefusalStatus:
		return true
	}
	return false
}

// resource is the requests made for one gem version. The compact index's info
// document is what Bundler reads to pick a version.
func resource(name, version string) engine.Resource {
	return engine.Resource{
		Metadata: "/info/" + name,
		Artifact: fmt.Sprintf("/gems/%s-%s.gem", name, version),
		URLs:     "/info/" + name,
	}
}

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(name string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   "1.0.0",
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{resource(name, "1.0.0")},
			Marker:    fixture.GemMarker(name, "1.0.0"),
		}
	}
	single := func(base string) engine.Ref { return ref(base + "-" + tag) }
	switch f {
	case engine.FixturePublished:
		name := "conf-pub-" + tag
		r := ref(name)
		r.Resources[0].Publish, r.Resources[0].PublishStatus, r.Resources[0].PublishMethod = "/api/v1/gems", http.StatusOK, http.MethodPost
		r.Marker = "conformance-published:" + name + "@1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return ref("rials"), true
	case engine.FixtureNearLookalike:
		return ref("nokogirriu"), true
	case engine.FixtureUnrelatedName:
		return ref("nokogiri-ui"), true
	case engine.FixtureSimple:
		return single("conf-simple"), true
	case engine.FixtureLarge:
		return single("conf-large"), true
	case engine.FixtureBadIntegrity:
		return single("conf-invalid-integrity"), true
	case engine.FixtureBadAttestation:
		return single("conf-bad-attestation"), true
	case engine.FixtureFresh:
		return single("conf-fresh"), true
	case engine.FixtureAged:
		return single("conf-aged"), true
	case engine.FixtureNoReleaseTime:
		return single("conf-notime"), true
	case engine.FixtureTransitive:
		r := single("conf-transitive")
		r.Resources = append(r.Resources, resource("conf-simple-"+tag, "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   fixture.GemMarker(name, v),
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
		name := "conf-missing-" + tag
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

// PublicFixture implements engine.PublicFixturer: the paths are the same
// against the public host.
func (a Adapter) PublicFixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	return a.fixtures(f, tag)
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	vars := map[string]string{
		"HOME":                        workdir + "/home",
		"GEM_HOME":                    workdir + "/gem-home",
		"BUNDLE_USER_HOME":            workdir + "/bundle-user",
		"BUNDLE_APP_CONFIG":           workdir + "/home/.bundle-app",
		"BUNDLE_PATH":                 "vendor",
		"BUNDLE_RETRY":                "2",
		"SSL_CERT_FILE":               env.CAPath,
		"LANG":                        "C.UTF-8",
		"NO_COLOR":                    "1",
		"KURRA_REGISTRY_URL":          strings.TrimSuffix(env.RegistryURL, "/"),
		"KURRA_GEM_SOURCE":            source(env),
		"BUNDLE_SILENCE_ROOT_WARNING": "1",
	}
	if env.Token != "" {
		vars["GEM_HOST_API_KEY"] = env.Token
	}
	return engine.ClientSetup{Workdir: workdir, Env: vars, Files: []engine.File{{Path: workdir + "/home/.keep"}}}
}

// source is the Gemfile source for the registry, with credentials in the URL
// when the client has a token.
func source(env engine.ClientEnv) string {
	u, _ := url.Parse(env.RegistryURL)
	if env.Token != "" {
		u.User = url.UserPassword(engine.BasicUser, env.Token)
	}
	return u.String()
}

// splitSpec splits "name@version"; an unpinned spec means any version.
func splitSpec(spec string) (name, version string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return name, version
	}
	return spec, ""
}

// gemfile is the shell that writes the app's Gemfile for a source (a shell
// word) with one gem, then runs the rest.
func gemfile(source, name, version, run string) string {
	line := fmt.Sprintf("gem '%s'", name)
	if version != "" {
		line = fmt.Sprintf("gem '%s', '= %s'", name, version)
	}
	return fmt.Sprintf(`set -e
mkdir -p %[1]s/home %[1]s/app && cd %[1]s/app
printf "source '%%s'\n%%s\n" %[2]s %[3]q > Gemfile
%[4]s`, workdir, source, line, run)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpPublish:
		lib := strings.ReplaceAll(name, "-", "_")
		script := fmt.Sprintf(`set -e
mkdir -p %[1]s/home
dir=%[1]s/publish-%[2]s
rm -rf "$dir" && mkdir -p "$dir/lib" && cd "$dir"
printf 'CONFORMANCE_MARKER = "%%s"\n' %[4]q > lib/%[5]s.rb
printf 'Gem::Specification.new do |s|\n  s.name = "%[2]s"\n  s.version = "%[3]s"\n  s.summary = "conformance"\n  s.authors = ["conformance"]\n  s.files = ["lib/%[5]s.rb"]\nend\n' > %[2]s.gemspec
gem build %[2]s.gemspec
gem push %[2]s-%[3]s.gem --host "$KURRA_REGISTRY_URL"`, workdir, name, version, ref.Marker, lib)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 3 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf(`mkdir -p %s/home && gem yank %s -v %s --host "$KURRA_REGISTRY_URL"`, workdir, name, version)}, Timeout: 2 * time.Minute}
	case engine.OpCI:
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf("set -e; cd %s/app; rm -rf vendor; bundle install --frozen", workdir)}, Timeout: 5 * time.Minute}
	default:
		return engine.Command{Argv: []string{"sh", "-c", gemfile(`"$KURRA_GEM_SOURCE"`, name, version, "bundle install")}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same install, from the public
// source.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	return engine.Command{Argv: []string{"sh", "-c", gemfile("https://rubygems.org", name, version, "bundle install")}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A gem is intact once Bundler has unpacked
// it and written its specification.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	lib := strings.ReplaceAll(name, "-", "_")
	script := fmt.Sprintf(`d=$(find %[1]s/app/vendor -type d -name %[2]s-%[3]s -path '*/gems/*' 2>/dev/null | head -n 1)
if [ -z "$d" ]; then echo absent
elif [ -f "$d/lib/%[4]s.rb" ] && ls %[1]s/app/vendor/ruby/*/specifications/%[2]s-%[3]s.gemspec >/dev/null 2>&1 && grep -qF %[5]q "$d/lib/%[4]s.rb"; then echo intact
else echo partial; fi`, workdir, name, version, lib, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{workdir + "/app/Gemfile", workdir + "/app/Gemfile.lock"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"ruby", "-e", "puts RUBY_VERSION"}, Timeout: 30 * time.Second}
}
