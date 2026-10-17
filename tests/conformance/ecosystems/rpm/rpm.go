// Package rpm adapts dnf to the conformance engine.
package rpm

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// Adapter is the rpm ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

// v1 and v2 are the versions the fixture publishes, release included.
const (
	v1 = "1.0-1"
	v2 = "2.0-1"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "rpm" }

// Clients implements engine.Adapter. The client is dnf of Fedora's current
// release.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "rpm", Client: "dnf", Version: "5", Image: "kurra-conformance-dnf:5", Build: "dnf"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "rpm", perm.RPMPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/rpm/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "rpm" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"dl.fedoraproject.org", "download.fedoraproject.org", "mirrors.fedoraproject.org"}
}

// Authorization implements engine.HTTPAuthorizer: dnf sends the repository's
// username and password as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// OSVEcosystem implements engine.OSVSourced: advisories are matched per
// release, which the repository's mirrors declare.
func (Adapter) OSVEcosystem() string { return stack.RPMOSVRelease }

// Supports implements engine.Adapter. dnf has no command to publish: a package
// reaches a hosted registry through the admin API, which the client container
// drives with curl.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadSignature, engine.CapIntegrity,
		engine.CapIndexSignature, engine.CapIndexVouches, engine.CapLicense, engine.CapLicenseFromFile, engine.CapLiveIndex,
		engine.CapNameJudgedOnFiles, engine.CapNoRevalidation, engine.CapPublish, engine.CapRegistrySignature, engine.CapReleaseTime,
		engine.CapRepeatsLookups, engine.CapSignedPackage, engine.CapUnpublish, engine.CapUnsignedPackage:
		return true
	}
	return false
}

func resource(name, version string) engine.Resource {
	file := fmt.Sprintf("/Packages/%s-%s.noarch.rpm", name, version)
	// repomd.xml is served whatever the repository holds, so a package that is
	// absent or refused shows at its file.
	return engine.Resource{Metadata: "/repodata/repomd.xml", Artifact: file, Entry: file}
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(base, version string) engine.Ref {
		name := base + "-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   version,
			Spec:      name + "@" + version,
			Resources: []engine.Resource{resource(name, version)},
			Marker:    fixture.RPMMarker(name, version),
		}
	}
	switch f {
	case engine.FixturePublished:
		r := ref("conf-pub", v1)
		// A hosted registry takes the package on the admin API and serves it as
		// a mirror does.
		r.Resources[0].Publish, r.Resources[0].PublishAdmin = "/api/v1/tenants/{tenant}/registries/{registry}/rpm-packages", true
		r.Resources[0].PublishMethod, r.Resources[0].PublishStatus = "POST", http.StatusCreated
		r.Marker = "conformance-published:" + r.Name + "@" + v1
		return r, true
	case engine.FixtureSimple, engine.FixtureIndexSigned:
		return ref("conf-simple", v1), true
	case engine.FixtureSigned:
		return ref("conf-signed", v1), true
	case engine.FixtureBadSignature:
		return ref("conf-badsig", v1), true
	case engine.FixtureLarge:
		return ref("conf-large", v1), true
	case engine.FixtureBadIntegrity:
		return ref("conf-invalid-integrity", v1), true
	case engine.FixtureFresh:
		return ref("conf-fresh", v1), true
	case engine.FixtureAged:
		return ref("conf-aged", v1), true
	case engine.FixtureNoReleaseTime:
		return ref("conf-notime", v1), true
	case engine.FixtureTransitive:
		// A package stands alone; the one it goes with is installed beside it.
		r := ref("conf-simple", v1)
		with := "conf-other-" + tag
		r.Spec = r.Name + "@" + v1 + "," + with + "@" + v1
		r.Resources = []engine.Resource{resource(r.Name, v1), resource(with, v1)}
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		rel := func(v string, fresh bool) engine.Release {
			return engine.Release{Version: v, Marker: fixture.RPMMarker(name, v), Artifact: resource(name, v).Artifact, Fresh: fresh}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: dnf picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(name, v1).Metadata}},
			Releases:  []engine.Release{rel(v1, false), rel(v2, true)},
		}, true
	case engine.FixtureMissing:
		name := "conf-missing-" + tag
		return engine.Ref{
			Fixture: f,
			Name:    name,
			Spec:    name + "@" + v1,
			Resources: []engine.Resource{{
				Metadata: "/nosuite/repodata/repomd.xml", // the repository has no such directory
				Artifact: resource(name, v1).Artifact,
			}},
		}, true
	}
	return engine.Ref{}, false
}

// PrepareFixture implements engine.FixturePreparer: a package signed with the
// repository key is verified against the key the registry is given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	if f != engine.FixtureSigned && f != engine.FixtureBadSignature && f != engine.FixtureIndexSigned {
		return
	}
	c.Once("rpm-signing-key", func() {
		c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
			"key_type": "openpgp", "label": "conformance", "public_key": fixture.RPMPublicKey(),
		}, nil)
	})
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	return engine.ClientSetup{
		Workdir: "/work",
		Env: map[string]string{
			"KURRA_RPM_URL": env.RegistryURL, "KURRA_RPM_USER": engine.BasicUser, "KURRA_RPM_PASSWORD": env.Token,
			"KURRA_CA": env.CAPath, "NO_COLOR": "1",
			"KURRA_RPM_API": env.AdminURL + "/registries/" + env.RegistryID + "/rpm-packages", "KURRA_TOKEN": env.Token,
		},
	}
}

// packages are the dnf specs of a ref ("name-1.0-1", or a bare name).
func packages(spec string) []string {
	var out []string
	for _, p := range strings.Split(spec, ",") {
		if name, version, ok := strings.Cut(p, "@"); ok {
			p = name + "-" + version
		}
		out = append(out, p)
	}
	return out
}

func nameOf(spec string) string {
	name, _, _ := strings.Cut(strings.Split(spec, ",")[0], "@")
	return name
}

// repoFile writes the .repo file for base. The credentials are the repository's
// own username and password; dnf sends them once the registry challenges.
const repoFile = `printf '[kurra]\nname=kurra\nbaseurl=%s\nenabled=1\ngpgcheck=0\nrepo_gpgcheck=0\nsslcacert=%s\nmetadata_expire=0\nskip_if_unavailable=False\n' "$BASE" "$KURRA_CA" > /etc/yum.repos.d/kurra.repo
if [ -n "$KURRA_RPM_PASSWORD" ]; then printf 'username=%s\npassword=%s\n' "$KURRA_RPM_USER" "$KURRA_RPM_PASSWORD" >> /etc/yum.repos.d/kurra.repo; fi
`

// upload sends the package, which the harness builds because the client holds
// no tool to make one, to the registry with the admin API. curl fails on any
// status above 399, so a refusal fails the command; it prints the status it was
// answered.
func upload(ref engine.Ref) string {
	name, version := nameVersion(ref)
	file := fmt.Sprintf("%s-%s.noarch.rpm", name, version)
	return fmt.Sprintf(`set -e
d=/work/upload && rm -rf "$d" && mkdir -p "$d" && cd "$d"
echo %[1]s | base64 -d > %[2]s
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$KURRA_CA" -H "Authorization: Bearer $KURRA_TOKEN" -F rpm=@%[2]s "$KURRA_RPM_API"`,
		base64.StdEncoding.EncodeToString(fixture.RPMPublishedPackage(name, version, ref.Marker)), file)
}

// remove takes a package out of the registry with the admin API.
func remove(ref engine.Ref) string {
	name, version := nameVersion(ref)
	ver, rel, _ := strings.Cut(version, "-")
	return fmt.Sprintf(`curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$KURRA_CA" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -d '{"name":%[1]q,"version":%[2]q,"release":%[3]q,"arch":"noarch"}' "$KURRA_RPM_API/remove"`, name, ver, rel)
}

// nameVersion is the package a spec names, split into its name and its
// version-release.
func nameVersion(ref engine.Ref) (name, version string) {
	name, version, _ = strings.Cut(strings.Split(ref.Spec, ",")[0], "@")
	return name, version
}

// Command implements engine.Adapter. The caches are cleared first, so each run
// asks the registry for the metadata again.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", upload(ref)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", remove(ref)}, Timeout: 2 * time.Minute}
	}
	base := `"$KURRA_RPM_URL"`
	if ref.Fixture == engine.FixtureMissing {
		base = `"${KURRA_RPM_URL}nosuite/"`
	}
	script := fmt.Sprintf(`set -e
rm -rf /var/cache/libdnf5 /var/cache/dnf /var/lib/dnf/repos
BASE=%s
%sdnf -y --refresh --setopt=install_weak_deps=False install %s`, base, repoFile, strings.Join(packages(ref.Spec), " "))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same install, from Fedora.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	script := fmt.Sprintf(`set -e
printf '[direct]\nname=direct\nbaseurl=https://dl.fedoraproject.org/pub/fedora/linux/releases/42/Everything/x86_64/os/\nenabled=1\ngpgcheck=0\nsslcacert=%%s\n' "$KURRA_CA" > /etc/yum.repos.d/direct.repo
dnf -y install %s`, nameOf(ref.Spec))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. An installed package carries the marker in
// its directory; rpm knowing a package whose files lack it is a partial
// install.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name := nameOf(ref.Spec)
	script := fmt.Sprintf(`if ! rpm -q %[1]s >/dev/null 2>&1; then echo absent
elif grep -qF %[2]q /opt/conformance/%[1]s/marker.txt 2>/dev/null; then echo intact
else echo partial; fi`, name, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter: a system has no project to carry.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "rpm -q --qf '%{VERSION}\\n' dnf5 2>/dev/null || rpm -q --qf '%{VERSION}\\n' dnf"}, Timeout: 60 * time.Second}
}
