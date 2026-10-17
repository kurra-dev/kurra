// Package cargo adapts the Cargo CLI to the conformance engine.
package cargo

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the Cargo ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir   = "/work"
	cargoHome = workdir + "/cargo-home"
	// registryName is the name the client's config gives the mirror.
	registryName = "kurra"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "cargo" }

// Clients implements engine.Adapter. Cargo ships with the Rust toolchain, so
// the client is the current stable toolchain's.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "cargo", Client: "cargo", Version: "1", Image: "kurra-conformance-cargo:1", Build: "cargo"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "cargo", perm.CargoPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/cargo/" + slug }

// OSVEcosystem implements engine.OSVSourced: Cargo's advisories are OSV's
// crates.io records.
func (Adapter) OSVEcosystem() string { return "crates.io" }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "cargo" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"index.crates.io", "static.crates.io", "crates.io"}
}

// Authorization implements engine.HTTPAuthorizer: Cargo sends the token as
// the whole header value, with no scheme.
func (Adapter) Authorization(token string) string { return token }

// Supports implements engine.Adapter.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapIntegrity, engine.CapExactReservations, engine.CapRetries429, engine.CapLicense, engine.CapLockfile, engine.CapLockfileURLs, engine.CapUnpublish, engine.CapMetadataURLs, engine.CapPublish, engine.CapRedirectDelivery, engine.CapReleaseTime, engine.CapTyposquat:
		return true
	}
	return false
}

func resource(name, version string) engine.Resource {
	return engine.Resource{
		Metadata: "/" + fixture.CargoIndexPath(name),
		Artifact: fmt.Sprintf("/api/v1/crates/%s/%s/download", name, version),
		// The download location is announced once for the registry.
		URLs: "/config.json",
	}
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	single := func(base string) engine.Ref {
		n := base + "-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{resource(n, "1.0.0")},
			Marker:    strings.TrimSpace(fixture.CargoMarker(n, "1.0.0")),
		}
	}
	fixed := func(n string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{resource(n, "1.0.0")},
			Marker:    strings.TrimSpace(fixture.CargoMarker(n, "1.0.0")),
		}
	}
	switch f {
	case engine.FixturePublished:
		n := "conf-pub-" + tag
		res := resource(n, "1.0.0")
		res.Publish, res.PublishStatus = "/api/v1/crates/new", http.StatusOK
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{res},
			Marker:    "conformance-published:" + n + "@1.0.0",
		}, true
	case engine.FixtureLookalike:
		return fixed("tokioo"), true
	case engine.FixtureNearLookalike:
		return fixed("serdee_jsno"), true
	case engine.FixtureUnrelatedName:
		return fixed("serde-ui"), true
	case engine.FixtureSimple:
		return single("conf-simple"), true
	case engine.FixtureLarge:
		return single("conf-large"), true
	case engine.FixtureBadIntegrity:
		return single("conf-invalid-integrity"), true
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
		n := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   strings.TrimSpace(fixture.CargoMarker(n, v)),
				Artifact: resource(n, v).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Spec:      n, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: "/" + fixture.CargoIndexPath(n)}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		n := "conf-missing-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{{Metadata: "/" + fixture.CargoIndexPath(n)}},
		}, true
	}
	return engine.Ref{}, false
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	var cfg strings.Builder
	fmt.Fprintf(&cfg, "[registries.%s]\nindex = \"sparse+%s\"\n", registryName, env.RegistryURL)
	if env.Token != "" {
		cfg.WriteString("credential-provider = \"cargo:token\"\n")
	}
	// Keep the default retry count (so retries are observable) but shorten
	// the per-request timeout so failures resolve fast.
	fmt.Fprintf(&cfg, "\n[http]\ncainfo = %q\ntimeout = 10\n\n[net]\nretry = 2\n\n[term]\ncolor = \"never\"\n", env.CAPath)

	vars := map[string]string{"CARGO_HOME": cargoHome, "NO_COLOR": "1"}
	if env.Token != "" {
		vars["CARGO_REGISTRIES_"+strings.ToUpper(registryName)+"_TOKEN"] = env.Token
	}
	return engine.ClientSetup{
		Workdir: workdir,
		Env:     vars,
		Files: []engine.File{
			// In CARGO_HOME, so commands run from any directory see it.
			{Path: cargoHome + "/config.toml", Content: []byte(cfg.String()), Mode: 0o600},
			{Path: workdir + "/src/lib.rs", Content: []byte("// conformance app\n")},
		},
	}
}

// projectScript writes the app's manifest with one dependency and builds it.
// The manifest is rewritten each time, so installs do not accumulate.
func projectScript(dep, version string, registry bool) string {
	reg := ""
	if registry {
		reg = fmt.Sprintf(", registry = %q", registryName)
	}
	return fmt.Sprintf(`set -e
cd %s
printf '[package]\nname = "conformance-app"\nversion = "1.0.0"\nedition = "2021"\n\n[dependencies]\n%s = { version = "%s"%s }\n' > Cargo.toml
cargo build --quiet`, workdir, dep, version, reg)
}

// splitSpec splits "name@version"; an unpinned spec means any version.
func splitSpec(spec string) (name, req string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return name, "=" + version
	}
	return spec, "*"
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	name, req := splitSpec(ref.Spec)
	switch op {
	case engine.OpPublish:
		// A throwaway crate whose MARKER is the Ref's marker, so what was
		// published can be recognised after it is installed again.
		version := strings.TrimPrefix(req, "=")
		dir := workdir + "/publish-" + name
		script := fmt.Sprintf(`set -e
rm -rf %[1]q && mkdir -p %[1]q/src && cd %[1]q
printf '[package]\nname = "%[2]s"\nversion = "%[3]s"\nedition = "2021"\ndescription = "conformance"\nlicense = "MIT"\n' > Cargo.toml
printf 'pub fn marker() {}\n' > src/lib.rs
printf '%%s\n' %[4]q > MARKER
cargo publish --registry %[5]s --no-verify --allow-dirty`, dir, name, version, ref.Marker, registryName)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 3 * time.Minute}
	case engine.OpUnpublish:
		version := strings.TrimPrefix(req, "=")
		return engine.Command{Argv: []string{"cargo", "yank", "--registry", registryName, "--version", version, name}, Timeout: 2 * time.Minute}
	case engine.OpCI:
		return engine.Command{Argv: []string{"sh", "-c", "cd " + workdir + " && cargo build --quiet --locked"}, Timeout: 3 * time.Minute}
	default:
		return engine.Command{Argv: []string{"sh", "-c", projectScript(name, req, true)}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same dependency, taken from
// the public registry.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	name, req := splitSpec(ref.Spec)
	return engine.Command{Argv: []string{"sh", "-c", projectScript(name, req, false)}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. The unpacked source is what a build
// uses; a downloaded but unpacked .crate is partial.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, req := splitSpec(ref.Spec)
	dir := name + "-" + strings.TrimPrefix(req, "=")
	script := fmt.Sprintf(`src=$(ls -d %[1]s/registry/src/*/%[2]s 2>/dev/null | head -n 1)
crate=$(ls %[1]s/registry/cache/*/%[2]s.crate 2>/dev/null | head -n 1)
if [ -z "$src" ] && [ -z "$crate" ]; then echo absent
elif [ -n "$src" ] && [ -f "$src/Cargo.toml" ] && [ -f "$src/src/lib.rs" ] && grep -qF %[3]q "$src/MARKER" 2>/dev/null; then echo intact
else echo partial; fi`, cargoHome, dir, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{workdir + "/Cargo.toml", workdir + "/Cargo.lock"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "cargo --version | cut -d' ' -f2"}, Timeout: 30 * time.Second}
}
