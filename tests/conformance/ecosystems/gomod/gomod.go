// Package gomod adapts the go command to the conformance engine.
package gomod

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the Go modules ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	appDir  = workdir + "/app"
	gopath  = workdir + "/gopath"
	modules = gopath + "/pkg/mod"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "go" }

// Clients implements engine.Adapter. The client is the go command of the
// current Go release.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "go", Client: "go", Version: "1.27", Image: "kurra-conformance-go:1.27", Build: "go"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "go", perm.GoPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/go/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "go" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "Go" }

// PublicHost implements engine.PublicHoster: kurra checks the modules of the
// public proxy against the checksum database.
func (Adapter) PublicHost() string { return "proxy.golang.org" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"proxy.golang.org", "sum.golang.org", "index.golang.org"}
}

// Authorization implements engine.HTTPAuthorizer: the go command sends its
// netrc credentials as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// ReservationPattern implements engine.ReservationNamer: a reservation covers
// a path prefix, and the module's group is the prefix a scenario owns.
func (Adapter) ReservationPattern(name string) string {
	parts := strings.SplitN(name, "/", 3)
	if len(parts) == 3 {
		return parts[0] + "/" + parts[1]
	}
	return name
}

// Supports implements engine.Adapter. The go command has no command to
// publish: a module reaches a hosted Go registry through the admin API, which
// the client container drives with curl. The checksum database is pinned to
// Google's key, so only a module it cannot vouch for is testable.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapFallsBack, engine.CapImmutableVersions,
		engine.CapLicense, engine.CapLockfile, engine.CapPublish, engine.CapRedirectDelivery, engine.CapRegistrySignature,
		engine.CapUnpublish, engine.CapUnsignedPackage, engine.CapReleaseTime, engine.CapPublisherReleaseTime, engine.CapRepeatsLookups,
		engine.CapTyposquat:
		return true
	}
	return false
}

// resource is the requests made for one module version. A pinned `go get`
// reads the version's .info, then its go.mod and zip; the .info is also the
// first file a refused version is turned away at.
func resource(path, version string) engine.Resource {
	return engine.Resource{
		Metadata: fmt.Sprintf("/%s/@v/%s.info", path, version),
		Listing:  fmt.Sprintf("/%s/@v/list", path),
		Artifact: fmt.Sprintf("/%s/@v/%s.zip", path, version),
	}
}

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(path string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      path,
			Version:   "v1.0.0",
			Spec:      path + "@v1.0.0",
			Resources: []engine.Resource{resource(path, "v1.0.0")},
			Marker:    fixture.GoMarker(path, "v1.0.0"),
		}
	}
	group := "example.com/conf-" + tag
	single := func(name string) engine.Ref { return ref(group + "/" + name) }
	switch f {
	case engine.FixturePublished:
		path := "example.com/conf-pub-" + tag + "/lib"
		r := ref(path)
		// A hosted registry takes the module on the admin API and serves it
		// under the same paths as a mirror.
		res := &r.Resources[0]
		res.Publish, res.PublishAdmin = "/api/v1/tenants/{tenant}/registries/{registry}/go-modules", true
		res.PublishMethod, res.PublishStatus = "POST", http.StatusCreated
		r.Marker = "conformance-published:" + path + "@v1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return ref("github.com/gin-gonnic/gin"), true
	case engine.FixtureNearLookalike:
		return ref("github.com/gin-gonnicc/gin"), true
	case engine.FixtureUnrelatedName:
		return ref("github.com/gin-gonic/gin-ui"), true
	case engine.FixtureSimple:
		return single("simple"), true
	case engine.FixtureLarge:
		return ref("example.com/conf-b-" + tag + "/large"), true
	case engine.FixtureFresh:
		return single("fresh"), true
	case engine.FixtureAged:
		return single("aged"), true
	case engine.FixtureNoReleaseTime:
		return single("notime"), true
	case engine.FixtureTransitive:
		r := single("transitive")
		r.Resources = append(r.Resources, resource(group+"/simple", "v1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		path := group + "/versions"
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version: v,
				Marker:  fixture.GoMarker(path, v),
				// A refused version is turned away at its .info.
				Artifact: resource(path, v).Metadata,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      path,
			Spec:      path, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: "/" + path + "/@v/list"}},
			Releases:  []engine.Release{release("v1.0.0", false), release("v1.1.0", true)},
		}, true
	case engine.FixtureMissing:
		path := group + "/missing"
		return engine.Ref{
			Fixture:   f,
			Name:      path,
			Spec:      path + "@v1.0.0",
			Resources: []engine.Resource{resource(path, "v1.0.0")},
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
		"HOME":          workdir + "/home",
		"GOPATH":        gopath,
		"GOCACHE":       workdir + "/gocache",
		"GOFLAGS":       "-mod=mod -modcacherw",
		"GOTOOLCHAIN":   "local",
		"GONOSUMDB":     "example.com,github.com",
		"GOPROXY":       strings.TrimSuffix(env.RegistryURL, "/"),
		"SSL_CERT_FILE": env.CAPath,
		"NO_COLOR":      "1",
		"KURRA_GO_API":  env.AdminURL + "/registries/" + env.RegistryID + "/go-modules",
		"KURRA_TOKEN":   env.Token,
	}
	var files []engine.File
	if env.Token != "" {
		// The go command sends netrc credentials after a 401 challenge, and
		// only to an https proxy.
		files = append(files, engine.File{
			Path:    workdir + "/home/.netrc",
			Content: []byte(fmt.Sprintf("machine %s login %s password %s\n", env.Host, engine.BasicUser, env.Token)),
			Mode:    0o600,
		})
	}
	return engine.ClientSetup{Workdir: workdir, Env: vars, Files: files}
}

// splitSpec splits "path@version"; an unpinned spec means the latest.
func splitSpec(spec string) (path, version string) {
	if path, version, ok := strings.Cut(spec, "@"); ok {
		return path, version
	}
	return spec, "latest"
}

// upload makes the source archive of a module that holds marker, with every
// file under path@version/ as the go command expects, and uploads it to the
// registry with the admin API. curl fails on any status above 399, so a
// refusal fails the command; it prints the status it was answered.
func upload(path, version, marker string) string {
	top, _, _ := strings.Cut(path, "/")
	return fmt.Sprintf(`set -e
dir=/work/upload && rm -rf "$dir" && mkdir -p "$dir/%[1]s@%[2]s" && cd "$dir"
printf 'module %[1]s\n\ngo 1.21\n' > "%[1]s@%[2]s/go.mod"
printf 'package lib\n\n// %%s\n' %[3]q > "%[1]s@%[2]s/marker.go"
zip -qrD mod.zip %[4]s
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -F module=%[1]s -F version=%[2]s -F zip=@mod.zip "$KURRA_GO_API"`, path, version, marker, top)
}

// remove takes a version of a module out of the registry with the admin API.
func remove(path, version string) string {
	return fmt.Sprintf(`curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -d '{"module":%[1]q,"version":%[2]q}' "$KURRA_GO_API/remove"`, path, version)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	path, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", upload(path, version, ref.Marker)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", remove(path, version)}, Timeout: 2 * time.Minute}
	case engine.OpCI:
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf("set -e; cd %s; chmod -R u+w %s 2>/dev/null || true; rm -rf %s; go mod download all", appDir, gopath, gopath)}, Timeout: 5 * time.Minute}
	default:
		// go get resolves the module; go mod download then fetches every
		// module of the build list, dependencies included.
		script := fmt.Sprintf(`set -e
mkdir -p %[1]s/home %[2]s && cd %[2]s
[ -f go.mod ] || go mod init conformance.test/app
go get %[3]s@%[4]s
go mod download all`, workdir, appDir, path, version)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same install, from the public
// proxy.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	path, version := splitSpec(ref.Spec)
	script := fmt.Sprintf(`set -e
mkdir -p %[1]s/home %[2]s && cd %[2]s
[ -f go.mod ] || go mod init conformance.test/app
GOPROXY=https://proxy.golang.org GONOSUMDB= go get %[3]s@%[4]s`, workdir, appDir, path, version)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. The extracted module is what a build uses;
// a downloaded but unextracted zip is partial.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	path, version := splitSpec(ref.Spec)
	dir := fmt.Sprintf("%s/%s@%s", modules, path, version)
	zip := fmt.Sprintf("%s/cache/download/%s/@v/%s.zip", modules, path, version)
	script := fmt.Sprintf(`if [ -d %[1]q ] && [ -f %[1]q/go.mod ] && grep -qF %[3]q %[1]q/marker.go 2>/dev/null; then echo intact
elif [ -d %[1]q ] || [ -e %[2]q ]; then echo partial
else echo absent; fi`, dir, zip, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{appDir + "/go.mod", appDir + "/go.sum"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "go env GOVERSION | sed 's/^go//'"}, Timeout: 30 * time.Second}
}
