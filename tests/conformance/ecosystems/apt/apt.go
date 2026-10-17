// Package apt adapts apt-get to the conformance engine.
package apt

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// Adapter is the apt ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	keyPath   = "/etc/conformance/apt-key.asc"
	sourcesTo = "/etc/apt/kurra.sources.d/kurra.sources"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "apt" }

// Clients implements engine.Adapter. The client is apt-get of Debian's current
// stable release.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "apt", Client: "apt-get", Version: "3.0", Image: "kurra-conformance-apt:3.0", Build: "apt"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "apt", perm.AptPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/apt/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "apt" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"deb.debian.org", "security.debian.org", "archive.ubuntu.com"}
}

// Authorization implements engine.HTTPAuthorizer: apt sends the credentials of
// an auth.conf entry as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// Supports implements engine.Adapter. A package is signed through its suite's
// Release, which the client verifies against a key; an unsigned suite is one
// the client is told to trust. apt has no command to publish: a .deb reaches a
// hosted registry through the admin API, which the client container drives with
// curl.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadSignature, engine.CapIntegrity, engine.CapLiveIndex, engine.CapNameJudgedOnFiles, engine.CapPublish, engine.CapRedirectDelivery,
		engine.CapRegistrySignature, engine.CapReleaseTime, engine.CapSignedPackage, engine.CapUnpublish, engine.CapUnsignedPackage:
		return true
	}
	return false
}

// OSVEcosystem implements engine.OSVSourced: advisories are matched per
// release, which the suite's mirrors declare.
func (Adapter) OSVEcosystem() string { return stack.AptOSVRelease }

// resource is the requests made for one package version of a suite. The suite's
// Release is the live-proxied document; the package is a file of the pool.
func resource(suite, name, version string) engine.Resource {
	// The index lists the versions; the Release only points at it.
	pool := fmt.Sprintf("/pool/main/%s/%s/%s_%s_all.deb", string(name[0]), name, name, version)
	// The index is served whatever the repository holds, so a package that is
	// absent or refused shows at its file.
	return engine.Resource{Metadata: fmt.Sprintf("/dists/%s/main/binary-amd64/Packages.gz", suite), Artifact: pool, Entry: pool}
}

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
	sig := ""
	switch f {
	case engine.FixtureSigned:
		sig = "signed"
	case engine.FixtureBadSignature:
		sig = "badsig"
	}
	suite := fixture.APTSuite(tag, sig)
	ref := func(base, version string) engine.Ref {
		name := base + "-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   version,
			Spec:      name + "@" + version,
			Resources: []engine.Resource{resource(suite, name, version)},
			Marker:    fixture.APTMarker(name, version),
		}
	}
	switch f {
	case engine.FixturePublished:
		r := ref("conf-pub", "1.0-1")
		// A hosted registry takes the .deb on the admin API, into the suite the
		// scenario's tag names, and keeps its pool without a component directory.
		pool := fmt.Sprintf("/pool/%s/%s/%s_1.0-1_all.deb", string(r.Name[0]), r.Name, r.Name)
		r.Resources[0].Artifact, r.Resources[0].Entry = pool, pool
		r.Resources[0].Publish, r.Resources[0].PublishAdmin = "/api/v1/tenants/{tenant}/registries/{registry}/apt-packages", true
		r.Resources[0].PublishMethod, r.Resources[0].PublishStatus = "POST", http.StatusCreated
		r.Marker = "conformance-published:" + r.Name + "@1.0-1"
		return r, true
	case engine.FixtureSimple, engine.FixtureSigned, engine.FixtureBadSignature:
		return ref("conf-simple", "1.0-1"), true
	case engine.FixtureLarge:
		return ref("conf-large", "1.0-1"), true
	case engine.FixtureBadIntegrity:
		return ref("conf-invalid-integrity", "1.0-1"), true
	case engine.FixtureFresh:
		return ref("conf-fresh", "1.0-1"), true
	case engine.FixtureAged:
		return ref("conf-aged", "1.0-1"), true
	case engine.FixtureNoReleaseTime:
		return ref("conf-notime", "1.0-1"), true
	case engine.FixtureTransitive:
		// A package stands alone; the one it goes with is installed beside it.
		r := ref("conf-simple", "1.0-1")
		with := "conf-other-" + tag
		r.Spec = "conf-simple-" + tag + "@1.0-1," + with + "@1.0-1"
		r.Resources = []engine.Resource{resource(suite, r.Name, "1.0-1"), resource(suite, with, "1.0-1")}
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{Version: v, Marker: fixture.APTMarker(name, v), Artifact: resource(suite, name, v).Artifact, Fresh: fresh}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: apt picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(suite, name, "1.0-1").Metadata}},
			Releases:  []engine.Release{release("1.0-1", false), release("2.0-1", true)},
		}, true
	case engine.FixtureMissing:
		name := "conf-missing-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name + "@1.0-1",
			Resources: []engine.Resource{{Metadata: "/dists/" + suite + "-nosuite/Release", Artifact: resource(suite, name, "1.0-1").Artifact}},
		}, true
	}
	return engine.Ref{}, false
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

// PrepareFixture implements engine.FixturePreparer: a suite signed with the
// repository key is verified against the key the registry is given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	if f != engine.FixtureSigned && f != engine.FixtureBadSignature {
		return
	}
	c.Once("apt-signing-key", func() {
		c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
			"key_type": "openpgp", "label": "conformance", "public_key": fixture.APTPublicKey(),
		}, nil)
	})
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	conf := fmt.Sprintf(`Acquire::https::CAInfo "%s";
Acquire::Retries "2";
APT::Architecture "amd64";
APT::Architectures "amd64";
Dir::Etc::sourcelist "/dev/null";
Dir::Etc::sourceparts "/etc/apt/kurra.sources.d";
APT::Install-Recommends "false";
Acquire::Languages "none";
`, env.CAPath)
	files := []engine.File{
		{Path: "/etc/apt/apt.conf.d/99kurra", Content: []byte(conf)},
		{Path: keyPath, Content: []byte(fixture.APTPublicKey())},
	}
	if env.Token != "" {
		auth := fmt.Sprintf("machine %s login %s password %s\n", strings.TrimSuffix(strings.TrimPrefix(env.RegistryURL, "https://"), "/")+"/", engine.BasicUser, env.Token)
		files = append(files, engine.File{Path: "/etc/apt/auth.conf.d/kurra.conf", Content: []byte(auth), Mode: 0o600})
	}
	return engine.ClientSetup{
		Workdir: "/work",
		Env: map[string]string{
			"KURRA_APT_URL": env.RegistryURL, "DEBIAN_FRONTEND": "noninteractive", "NO_COLOR": "1",
			"KURRA_APT_API": env.AdminURL + "/registries/" + env.RegistryID + "/apt-packages", "KURRA_TOKEN": env.Token, "KURRA_CA": env.CAPath,
		},
		Files: files,
	}
}

// pkgSpec is one package a spec names.
type pkgSpec struct{ name, version string }

// parseSpec splits "name@version[,name@version]"; an unpinned name has no
// version.
func parseSpec(spec string) (pkgs []pkgSpec) {
	for _, part := range strings.Split(spec, ",") {
		name, version, _ := strings.Cut(part, "@")
		pkgs = append(pkgs, pkgSpec{name, version})
	}
	return pkgs
}

var tagOfName = regexp.MustCompile(`-(t[a-z0-9]+)$`)

// suiteOf is the suite a ref's packages are in: the scenario's tag, signed as
// the fixture says.
func suiteOf(ref engine.Ref) string {
	name := ref.Name
	if m := tagOfName.FindStringSubmatch(name); m != nil {
		sig := ""
		switch ref.Fixture {
		case engine.FixtureSigned:
			sig = "signed"
		case engine.FixtureBadSignature:
			sig = "badsig"
		}
		if ref.Fixture == engine.FixtureMissing {
			return fixture.APTSuite(m[1], "") + "-nosuite" // the repository has no such suite
		}
		return fixture.APTSuite(m[1], sig)
	}
	return ""
}

// trust is the sources entry that says how the suite's Release is trusted.
func trust(suite string) string {
	if strings.HasSuffix(suite, "-signed") || strings.HasSuffix(suite, "-badsig") {
		return "Signed-By: " + keyPath
	}
	return "Trusted: yes"
}

func install(ref engine.Ref, uri string) string {
	pkgs, suite := parseSpec(ref.Spec), suiteOf(ref)
	var args []string
	for _, p := range pkgs {
		if p.version != "" {
			args = append(args, p.name+"="+p.version)
		} else {
			args = append(args, p.name)
		}
	}
	// The lists a run keeps would hide the index requests of the next one.
	return fmt.Sprintf(`set -e
rm -rf /var/lib/apt/lists/*
printf 'Types: deb\nURIs: %%s\nSuites: %[1]s\nComponents: main\n%[2]s\n' "%[3]s" > %[4]s
apt-get update -q
apt-get install -y -q %[5]s`, suite, trust(suite), uri, sourcesTo, strings.Join(args, " "))
}

// upload builds a package that holds marker where the probe looks, with dpkg-deb,
// and uploads it into the ref's suite with the admin API. curl fails on any
// status above 399, so a refusal fails the command; it prints the status it was
// answered.
func upload(ref engine.Ref) string {
	p := parseSpec(ref.Spec)[0]
	return fmt.Sprintf(`set -e
d=/work/upload && rm -rf "$d" && mkdir -p "$d/pkg/DEBIAN" "$d/pkg/opt/conformance/%[1]s" && cd "$d"
printf 'Package: %[1]s\nVersion: %[2]s\nArchitecture: all\nMaintainer: Conformance <conformance@example.test>\nDescription: conformance fixture\n' > pkg/DEBIAN/control
printf '%%s' %[3]q > pkg/opt/conformance/%[1]s/marker.txt
dpkg-deb --build --root-owner-group pkg %[1]s_%[2]s_all.deb >/dev/null
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$KURRA_CA" -H "Authorization: Bearer $KURRA_TOKEN" -F suite=%[4]s -F component=main -F deb=@%[1]s_%[2]s_all.deb "$KURRA_APT_API"`,
		p.name, p.version, ref.Marker, suiteOf(ref))
}

// remove takes a package out of the registry with the admin API.
func remove(ref engine.Ref) string {
	p := parseSpec(ref.Spec)[0]
	return fmt.Sprintf(`curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$KURRA_CA" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -d '{"name":%[1]q,"version":%[2]q,"arch":"all"}' "$KURRA_APT_API/remove"`, p.name, p.version)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", upload(ref)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", remove(ref)}, Timeout: 2 * time.Minute}
	}
	return engine.Command{Argv: []string{"sh", "-c", install(ref, "$KURRA_APT_URL")}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same install, from Debian.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	pkgs := parseSpec(ref.Spec)
	script := fmt.Sprintf(`set -e
printf 'Types: deb\nURIs: https://deb.debian.org/debian\nSuites: stable\nComponents: main\nTrusted: yes\n' > %s
apt-get update -q
apt-get install -y -q %s`, sourcesTo, pkgs[0].name)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. An installed package carries the marker in
// its documentation directory; dpkg knowing a package whose files lack it is a
// partial install.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name := parseSpec(ref.Spec)[0].name
	script := fmt.Sprintf(`if ! dpkg -s %[1]s >/dev/null 2>&1; then echo absent
elif grep -qF %[2]q /opt/conformance/%[1]s/marker.txt 2>/dev/null; then echo intact
else echo partial; fi`, name, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter: a system has no project to carry.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "apt-get --version | head -n 1 | awk '{print $2}'"}, Timeout: 60 * time.Second}
}
