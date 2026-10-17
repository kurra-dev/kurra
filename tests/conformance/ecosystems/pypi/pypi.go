// Package pypi adapts pip and twine to the conformance engine.
package pypi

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
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// Adapter is the PyPI ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	// site is where pip installs, so what a run installed is easy to find.
	site = workdir + "/site"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "pypi" }

// Clients implements engine.Adapter. The client is pip on the current stable
// Python, with twine alongside for publishing.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "pypi", Client: "pip", Version: "3.12", Image: "kurra-conformance-python:3.12", Build: "python"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "pypi", perm.PyPIPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/pypi/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "pypi" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "PyPI" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"pypi.org", "files.pythonhosted.org", "upload.pypi.org"}
}

// Authorization implements engine.HTTPAuthorizer: kurra reads a PyPI token as
// the password of HTTP Basic credentials, the form pip sends.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// Supports implements engine.Adapter.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAttestation, engine.CapAuth, engine.CapBadAttestation, engine.CapIntegrity, engine.CapLicense, engine.CapListingMarker, engine.CapMetadataURLs,
		engine.CapPublish, engine.CapRedirectDelivery, engine.CapReleaseTime, engine.CapTyposquat, engine.CapUpstreamRefusalStatus, engine.CapView:
		return true
	}
	return false
}

// resource is the requests made for one project version. A mirror's file path
// carries the origin of the file, which is the fixture of the scope.
func resource(name, version, origin string) engine.Resource {
	norm := fixture.NormalizePyPI(name)
	file := "packages/" + norm + "/" + fixture.PyPIWheelName(name, version)
	return engine.Resource{
		Metadata:         "/simple/" + norm + "/",
		Artifact:         fmt.Sprintf("/files/%s/%s/%s", norm, origin, file),
		UpstreamArtifact: "/" + file,
	}
}

// PublicHost implements engine.PublicHoster: kurra runs its attestation check
// for files of the public index, which is pypi.org.
func (Adapter) PublicHost() string { return "pypi.org" }

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	return a.fixtures(f, tag, "http/"+stack.FixtureHostForTag(tag)+":8080")
}

// PublicFixture implements engine.PublicFixturer: against the public host a
// file's origin is that host over TLS.
func (a Adapter) PublicFixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	return a.fixtures(f, tag, "https/"+a.PublicHost())
}

func (Adapter) fixtures(f engine.Fixture, tag, origin string) (engine.Ref, bool) {
	ref := func(name string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   "1.0.0",
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{resource(name, "1.0.0", origin)},
			Marker:    strings.TrimSpace(fixture.PyPIMarker(name, "1.0.0")),
		}
	}
	single := func(base string) engine.Ref { return ref(base + "-" + tag) }
	switch f {
	case engine.FixturePublished:
		name := "conf-pub-" + tag
		r := ref(name)
		// A hosted registry serves its own files by name.
		r.Resources[0].Artifact = fmt.Sprintf("/files/%s/%s", name, fixture.PyPIWheelName(name, "1.0.0"))
		r.Resources[0].Publish, r.Resources[0].PublishStatus, r.Resources[0].PublishMethod = "/legacy/", http.StatusOK, http.MethodPost
		r.Marker = "conformance-published:" + name + "@1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return ref("reqeusts"), true
	case engine.FixtureNearLookalike:
		return ref("reqeuestss"), true
	case engine.FixtureUnrelatedName:
		return ref("requests-ui"), true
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
		r.Resources = append(r.Resources, resource("conf-simple-"+tag, "1.0.0", origin))
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   strings.TrimSpace(fixture.PyPIMarker(name, v)),
				Artifact: resource(name, v, origin).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0", origin).Metadata}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		name := "conf-missing-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0", origin).Metadata}},
		}, true
	}
	return engine.Ref{}, false
}

// mkwheel writes a one-file wheel whose MARKER is the Ref's marker.
const mkwheel = `import base64, hashlib, sys, zipfile

name, version, marker, out = sys.argv[1:5]
module = name.replace("-", "_")
dist = f"{module}-{version}.dist-info"
files = {
    f"{module}/__init__.py": "",
    f"{module}/MARKER": marker + "\n",
    f"{dist}/METADATA": f"Metadata-Version: 2.1\nName: {name}\nVersion: {version}\n",
    f"{dist}/WHEEL": "Wheel-Version: 1.0\nGenerator: conformance\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
}
record = "".join(
    f"{p},sha256={base64.urlsafe_b64encode(hashlib.sha256(c.encode()).digest()).rstrip(b'=').decode()},{len(c)}\n"
    for p, c in files.items()
)
files[f"{dist}/RECORD"] = record + f"{dist}/RECORD,,\n"
with zipfile.ZipFile(out, "w") as z:
    for p, c in files.items():
        z.writestr(p, c)
`

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	index, _ := url.Parse(env.RegistryURL + "simple/")
	if env.Token != "" {
		index.User = url.UserPassword(engine.BasicUser, env.Token)
	}
	vars := map[string]string{
		"PIP_INDEX_URL":                 index.String(),
		"PIP_CERT":                      env.CAPath,
		"SSL_CERT_FILE":                 env.CAPath,
		"REQUESTS_CA_BUNDLE":            env.CAPath,
		"PIP_DISABLE_PIP_VERSION_CHECK": "1",
		"PIP_NO_INPUT":                  "1",
		"PIP_NO_CACHE_DIR":              "1",
		// Keep the default retry count (so retries are observable) but
		// shorten the per-request timeout so failures resolve fast.
		"PIP_RETRIES":          "2",
		"PIP_TIMEOUT":          "10",
		"TWINE_REPOSITORY_URL": env.RegistryURL + "legacy/",
		"NO_COLOR":             "1",
	}
	if env.Token != "" {
		vars["TWINE_USERNAME"] = engine.BasicUser
		vars["TWINE_PASSWORD"] = env.Token
	}
	return engine.ClientSetup{
		Workdir: workdir,
		Env:     vars,
		Files:   []engine.File{{Path: workdir + "/mkwheel.py", Content: []byte(mkwheel)}},
	}
}

// splitSpec splits "name@version"; an unpinned spec means any version.
func splitSpec(spec string) (name, version string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return name, version
	}
	return spec, ""
}

// requirement is the pip requirement a spec stands for.
func requirement(spec string) string {
	name, version := splitSpec(spec)
	if version == "" {
		return name
	}
	return name + "==" + version
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpView:
		return engine.Command{Argv: []string{"pip", "index", "versions", name}, Timeout: 90 * time.Second}
	case engine.OpPublish:
		script := fmt.Sprintf(`set -e
cd %s
rm -rf dist && mkdir dist
python mkwheel.py %q %q %q dist/%s
twine upload --non-interactive --disable-progress-bar dist/*.whl`, workdir, name, version, ref.Marker, fixture.PyPIWheelName(name, version))
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 3 * time.Minute}
	default:
		return engine.Command{Argv: []string{"pip", "install", "--target", site, requirement(ref.Spec)}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same install, from the public
// index.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	return engine.Command{Argv: []string{"pip", "install", "--target", site, "--index-url", "https://pypi.org/simple/", requirement(ref.Spec)}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	module := fixture.PyPIModule(name)
	script := fmt.Sprintf(`d=%q
if [ ! -e "$d" ] && ! ls %s/%s-*.dist-info >/dev/null 2>&1; then echo absent
elif [ -f "$d/__init__.py" ] && [ -f %s/%s-%s.dist-info/RECORD ] && grep -qF %q "$d/MARKER" 2>/dev/null; then echo intact
else echo partial; fi`, site+"/"+module, site, module, site, module, version, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"python", "-c", "import platform; print(platform.python_version())"}, Timeout: 30 * time.Second}
}
