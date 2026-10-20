// Package apk adapts Alpine's apk to the conformance engine.
package apk

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the apk ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

// branch is the Alpine branch the repositories are served under; advisories
// are matched to it.
const branch = "v3.20"

// Name implements engine.Adapter.
func (Adapter) Name() string { return "apk" }

// Clients implements engine.Adapter. The client is apk of Alpine's current
// stable release.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "apk", Client: "apk", Version: "3", Image: "kurra-conformance-apk:3", Build: "apk"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "apk", perm.ApkPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/apk/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "apk" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string { return []string{"dl-cdn.alpinelinux.org"} }

// Authorization implements engine.HTTPAuthorizer: apk sends the credentials of
// its repository URL as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// OSVEcosystem implements engine.OSVSourced: advisories are matched per
// branch, which the repository path names.
func (Adapter) OSVEcosystem() string { return "Alpine:" + branch }

// Supports implements engine.Adapter. apk has no command to publish: a package
// reaches a hosted registry through the admin API, which the client container
// drives with curl.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadSignature, engine.CapFallsBack,
		engine.CapIndexSignature, engine.CapLicense, engine.CapLicenseFromFile, engine.CapLiveIndex, engine.CapNameJudgedOnFiles,
		engine.CapNoRevalidation, engine.CapPublish, engine.CapPublisherReleaseTime, engine.CapRegistrySignature, engine.CapReleaseTime,
		engine.CapSignedPackage, engine.CapUnpublish, engine.CapUnsignedPackage:
		return true
	}
	return false
}

func resource(repo, name, version string) engine.Resource {
	dir := fmt.Sprintf("/%s/%s/%s/", branch, repo, fixture.APKArch)
	file := dir + name + "-" + version + ".apk"
	// The index is served whatever the repository holds, so a package that is
	// absent or refused shows at its file.
	return engine.Resource{Metadata: dir + "APKINDEX.tar.gz", Artifact: file, Entry: file}
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	sig := ""
	switch f {
	case engine.FixtureSigned:
		sig = "signed"
	case engine.FixtureBadSignature:
		sig = "badsig"
	}
	repo := fixture.APKRepository(tag, sig)
	ref := func(base, version string) engine.Ref {
		name := base + "-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   version,
			Spec:      name + "@" + version,
			Resources: []engine.Resource{resource(repo, name, version)},
			Marker:    fixture.APKMarker(name, version),
		}
	}
	switch f {
	case engine.FixturePublished:
		// A hosted registry has the repository main, takes the package on the
		// admin API and serves it as a mirror does.
		name := "conf-pub-" + tag
		r := engine.Ref{
			Fixture:   f,
			Name:      name,
			Version:   "1.0-r0",
			Spec:      name + "@1.0-r0",
			Resources: []engine.Resource{resource("main", name, "1.0-r0")},
			Marker:    "conformance-published:" + name + "@1.0-r0",
		}
		r.Resources[0].Publish, r.Resources[0].PublishAdmin = "/api/v1/tenants/{tenant}/registries/{registry}/apk-packages", true
		r.Resources[0].PublishMethod, r.Resources[0].PublishStatus = "POST", http.StatusCreated
		return r, true
	case engine.FixtureSimple, engine.FixtureSigned, engine.FixtureBadSignature:
		return ref("conf-simple", "1.0-r0"), true
	case engine.FixtureLarge:
		return ref("conf-large", "1.0-r0"), true
	case engine.FixtureFresh:
		return ref("conf-fresh", "1.0-r0"), true
	case engine.FixtureAged:
		return ref("conf-aged", "1.0-r0"), true
	case engine.FixtureNoReleaseTime:
		return ref("conf-notime", "1.0-r0"), true
	case engine.FixtureTransitive:
		// A package stands alone; the one it goes with is installed beside it.
		r := ref("conf-simple", "1.0-r0")
		with := "conf-other-" + tag
		r.Spec = r.Name + "@1.0-r0," + with + "@1.0-r0"
		r.Resources = []engine.Resource{resource(repo, r.Name, "1.0-r0"), resource(repo, with, "1.0-r0")}
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{Version: v, Marker: fixture.APKMarker(name, v), Artifact: resource(repo, name, v).Artifact, Fresh: fresh}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: apk picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(repo, name, "1.0-r0").Metadata}},
			Releases:  []engine.Release{release("1.0-r0", false), release("2.0-r0", true)},
		}, true
	case engine.FixtureMissing:
		name := "conf-missing-" + tag
		return engine.Ref{
			Fixture: f,
			Name:    name,
			Spec:    name + "@1.0-r0",
			Resources: []engine.Resource{{
				Metadata: fmt.Sprintf("/%s/%s-nosuite/%s/APKINDEX.tar.gz", branch, repo, fixture.APKArch),
				Artifact: resource(repo, name, "1.0-r0").Artifact,
			}},
		}, true
	}
	return engine.Ref{}, false
}

// PrepareFixture implements engine.FixturePreparer: a repository signed with
// the repository key is verified against the key the registry is given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	if f != engine.FixtureSigned && f != engine.FixtureBadSignature {
		return
	}
	c.Once("apk-signing-key", func() {
		c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
			"key_type": "rsa", "label": fixture.APKKeyName, "public_key": fixture.APKPublicKey(),
		}, nil)
	})
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	base := strings.TrimSuffix(env.RegistryURL, "/")
	if env.Token != "" {
		if u, err := url.Parse(base); err == nil {
			u.User = url.UserPassword(engine.BasicUser, env.Token)
			base = u.String()
		}
	}
	return engine.ClientSetup{
		Workdir: "/work",
		Env: map[string]string{
			"KURRA_APK_URL": base, "SSL_CERT_FILE": env.CAPath, "NO_COLOR": "1",
			"KURRA_APK_API": env.AdminURL + "/registries/" + env.RegistryID + "/apk-packages", "KURRA_TOKEN": env.Token,
		},
		Files: []engine.File{
			{Path: "/etc/apk/arch", Content: []byte(fixture.APKArch + "\n")},
			{Path: "/etc/apk/keys/" + fixture.APKKeyName, Content: []byte(fixture.APKPublicKey())},
		},
	}
}

var tagOfName = regexp.MustCompile(`-(t[a-z0-9]+)$`)

// repositoryOf is the repository a ref's packages are in: the scenario's tag,
// signed as the fixture says.
func repositoryOf(ref engine.Ref) string {
	if ref.Fixture == engine.FixturePublished {
		return "main" // the repository a hosted registry has
	}
	m := tagOfName.FindStringSubmatch(ref.Name)
	if m == nil {
		return ""
	}
	sig := ""
	switch ref.Fixture {
	case engine.FixtureSigned:
		sig = "signed"
	case engine.FixtureBadSignature:
		sig = "badsig"
	}
	repo := fixture.APKRepository(m[1], sig)
	if ref.Fixture == engine.FixtureMissing {
		repo += "-nosuite" // the repository has no such directory
	}
	return repo
}

// packages are what a spec ("a@1,b@1" or a bare name) asks apk for: apk pins a
// version with "=", and uses "@" for repository tags.
func packages(spec string) []string {
	return strings.Split(strings.ReplaceAll(spec, "@", "="), ",")
}

// install writes the repository line and adds the packages; packages are
// unsigned or signed by a key the client does not hold, so it is told to accept
// them and kurra's signature policy is what is under test.
func install(ref engine.Ref) string {
	return fmt.Sprintf(`set -e
printf '%%s/%[1]s/%[2]s\n' "$KURRA_APK_URL" > /etc/apk/repositories
rm -rf /var/cache/apk/*
apk add --no-cache --allow-untrusted --no-progress %[3]s`, branch, repositoryOf(ref), strings.Join(packages(ref.Spec), " "))
}

// nameVersion is the package a spec names, split into its name and version.
func nameVersion(ref engine.Ref) (name, version string) {
	name, version, _ = strings.Cut(packages(ref.Spec)[0], "=")
	return name, version
}

// upload sends the package, which the harness builds because the client holds no
// tools to make one, to the registry with the admin API. curl fails on any
// status above 399, so a refusal fails the command; it prints the status it was
// answered.
func upload(ref engine.Ref) string {
	name, version := nameVersion(ref)
	pkg := fixture.APKPublishedPackage(name, version, ref.Marker)
	return fmt.Sprintf(`set -e
d=/work/upload && rm -rf "$d" && mkdir -p "$d" && cd "$d"
echo %[1]s | base64 -d > %[2]s-%[3]s.apk
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -F branch=%[4]s -F apk=@%[2]s-%[3]s.apk "$KURRA_APK_API"`,
		base64.StdEncoding.EncodeToString(pkg), name, version, branch)
}

// remove takes a package out of the registry with the admin API.
func remove(ref engine.Ref) string {
	name, version := nameVersion(ref)
	return fmt.Sprintf(`curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -d '{"name":%[1]q,"version":%[2]q}' "$KURRA_APK_API/remove"`, name, version)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", upload(ref)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", remove(ref)}, Timeout: 2 * time.Minute}
	}
	return engine.Command{Argv: []string{"sh", "-c", install(ref)}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same install, from Alpine.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	script := fmt.Sprintf(`set -e
printf 'https://dl-cdn.alpinelinux.org/alpine/%s/main\n' > /etc/apk/repositories
apk add --no-cache --no-progress %s`, branch, strings.SplitN(packages(ref.Spec)[0], "=", 2)[0])
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. An installed package carries the marker in
// its directory; apk knowing a package whose files lack it is a partial
// install.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name := strings.SplitN(packages(ref.Spec)[0], "=", 2)[0]
	script := fmt.Sprintf(`if ! apk info -e %[1]s >/dev/null 2>&1; then echo absent
elif grep -qF %[2]q /opt/conformance/%[1]s/marker.txt 2>/dev/null; then echo intact
else echo partial; fi`, name, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter: a system has no project to carry.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "apk --version | awk '{print $2}' | tr -d ,"}, Timeout: 60 * time.Second}
}
