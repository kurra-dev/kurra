// Package maven adapts the mvn command to the conformance engine.
package maven

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/sigstoretest"
)

// Adapter is the Maven ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	appDir  = workdir + "/app"
	repo    = workdir + "/m2"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "maven" }

// Clients implements engine.Adapter. The client is the current Maven release.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "maven", Client: "mvn", Version: "3.10", Image: "kurra-conformance-maven:3.10", Build: "maven"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "maven", perm.MavenPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/maven/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "maven" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "Maven" }

// PublicHost implements engine.PublicHoster: kurra checks the artifacts of
// Maven Central against their signatures.
func (Adapter) PublicHost() string { return "repo1.maven.org" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"repo1.maven.org", "repo.maven.apache.org", "search.maven.org"}
}

// Authorization implements engine.HTTPAuthorizer: Maven sends a server's
// credentials as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// ReservationPattern implements engine.ReservationNamer: a Maven reservation
// covers a groupId.
func (Adapter) ReservationPattern(name string) string {
	group, _, _ := strings.Cut(name, ":")
	return group
}

// Supports implements engine.Adapter. The client resolves artifacts as build
// extensions, which needs no plugin from a repository.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadSignature, engine.CapFallsBack,
		engine.CapIntegrity, engine.CapLicense, engine.CapPublish, engine.CapRedirectDelivery, engine.CapRegistrySignature,
		engine.CapSignedPackage, engine.CapUnsignedPackage, engine.CapReleaseTime, engine.CapTyposquat, engine.CapHostedSignature, engine.CapHostedAttestation,
		engine.CapAttestation, engine.CapBadAttestation, engine.CapOrgTrustRoot:
		return true
	}
	return false
}

// layout is the directory of an artifact in a repository.
func layout(name string) string {
	group, artifact, _ := strings.Cut(name, ":")
	return strings.ReplaceAll(group, ".", "/") + "/" + artifact
}

// resource is the requests made for one artifact version. Maven reads a
// version's POM first, which is also where a refused version is turned away;
// maven-metadata.xml is the live-proxied listing.
func resource(name, version string) engine.Resource {
	_, artifact, _ := strings.Cut(name, ":")
	dir := fmt.Sprintf("/%s/%s", layout(name), version)
	return engine.Resource{
		Metadata: fmt.Sprintf("%s/%s-%s.pom", dir, artifact, version),
		Listing:  fmt.Sprintf("/%s/maven-metadata.xml", layout(name)),
		Artifact: fmt.Sprintf("%s/%s-%s.jar", dir, artifact, version),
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
			Marker:    fixture.MavenMarker(group(name), artifactOf(name), "1.0.0"),
		}
	}
	grp := "conf-" + tag
	single := func(artifact string) engine.Ref { return ref(grp + ":" + artifact) }
	switch f {
	case engine.FixturePublished:
		name := "conf-pub-" + tag + ":lib"
		r := ref(name)
		// Deploying PUTs the jar among other files; the jar is the one named.
		r.Resources[0].Publish, r.Resources[0].PublishStatus = r.Resources[0].Artifact, http.StatusCreated
		r.Marker = "conformance-published:" + name + "@1.0.0"
		return r, true
	case engine.FixturePublishedSigned, engine.FixturePublishedBadSignature,
		engine.FixturePublishedAttested, engine.FixturePublishedBadAttestation:
		// The files are made here, so their signatures and attestations can be;
		// the jar is the one named.
		name := "conf-pubsig-" + tag + ":lib"
		r := ref(name)
		r.Resources[0].Publish, r.Resources[0].PublishStatus = r.Resources[0].Artifact, http.StatusCreated
		return r, true
	case engine.FixtureLookalike:
		return ref("org.apache.commonss:commons-lang3"), true
	case engine.FixtureNearLookalike:
		return ref("com.google.guavaa:guavaa"), true
	case engine.FixtureUnrelatedName:
		return ref("org.apache.commons:commons-lang3-ui"), true
	case engine.FixtureSimple:
		return single("simple"), true
	case engine.FixtureSigned:
		return single("signed"), true
	case engine.FixtureBadSignature:
		return single("badsig"), true
	case engine.FixtureAttested:
		return single("attested"), true
	case engine.FixtureBadAttestation:
		return single("badattest"), true
	case engine.FixtureLarge:
		return ref("conf-b-" + tag + ":large"), true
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
		r.Resources = append(r.Resources, resource(grp+":simple", "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		name := grp + ":versions"
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version: v,
				Marker:  fixture.MavenMarker(group(name), artifactOf(name), v),
				// A refused version is turned away at its POM.
				Artifact: resource(name, v).Metadata,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0").Listing}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		name := grp + ":missing"
		return engine.Ref{
			Fixture: f,
			Name:    name,
			Spec:    name + "@1.0.0",
			// A range is resolved from the listing, which is all a missing
			// artifact is asked for.
			Resources: []engine.Resource{{Metadata: resource(name, "1.0.0").Listing}},
		}, true
	}
	return engine.Ref{}, false
}

func group(name string) string {
	g, _, _ := strings.Cut(name, ":")
	return g
}

func artifactOf(name string) string {
	_, a, _ := strings.Cut(name, ":")
	return a
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

// PrepareFixture implements engine.FixturePreparer: files signed with the
// repository key verify against the key the registry is given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	if f != engine.FixtureSigned && f != engine.FixtureBadSignature {
		return
	}
	c.Once("maven-signing-key", func() {
		c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
			"key_type": "openpgp", "label": "conformance", "public_key": fixture.MavenPublicKey(),
		}, nil)
	})
}

// PublicFixture implements engine.PublicFixturer: the paths are the same
// against the public host.
func (a Adapter) PublicFixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	return a.fixtures(f, tag)
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	registry := strings.TrimSuffix(env.RegistryURL, "/")
	servers := ""
	if env.Token != "" {
		servers = fmt.Sprintf("<servers><server><id>kurra</id><username>%s</username><password>%s</password></server></servers>", engine.BasicUser, env.Token)
	}
	settings := fmt.Sprintf(`<settings>
<localRepository>%s</localRepository>
<mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>%s</url></mirror></mirrors>
%s
</settings>
`, repo, registry, servers)
	// Maven reads the registry as a mirror of every repository, plugins
	// included, so the client trusts the stack's CA through a trust store.
	opts := "-Djavax.net.ssl.trustStore=" + workdir + "/ts.jks -Djavax.net.ssl.trustStorePassword=changeit"
	return engine.ClientSetup{
		Workdir: workdir,
		Env: map[string]string{
			"HOME":               workdir + "/home",
			"MAVEN_OPTS":         opts,
			"KURRA_CA":           env.CAPath,
			"KURRA_REGISTRY_URL": registry,
			"KURRA_TOKEN":        env.Token,
			"NO_COLOR":           "1",
		},
		Files: []engine.File{{Path: workdir + "/home/.m2/settings.xml", Content: []byte(settings), Mode: 0o600}},
	}
}

// splitSpec splits "group:artifact@version"; an unpinned spec means any.
func splitSpec(spec string) (name, version string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return name, version
	}
	return spec, "[0,)"
}

// requirement is the extension version a spec asks for. A pinned version is
// the range that holds it and nothing above, which Maven resolves through the
// artifact's maven-metadata.xml; an exact version would not read it.
func requirement(version string) string {
	if strings.ContainsAny(version, "[(") {
		return version
	}
	parts := strings.Split(version, ".")
	last, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return version
	}
	parts[len(parts)-1] = strconv.Itoa(last + 1)
	return "[" + version + "," + strings.Join(parts, ".") + ")"
}

// trust makes the trust store the client is configured to use.
const trust = `[ -f /work/ts.jks ] || keytool -importcert -noprompt -alias conformance -file "$KURRA_CA" -keystore /work/ts.jks -storepass changeit >/dev/null`

// resolve lists name:version as a build extension of the app and has Maven
// load it, which resolves the artifact and its dependencies.
func resolve(settings, name, version string) string {
	group, artifact, _ := strings.Cut(name, ":")
	return fmt.Sprintf(`set -e
%[1]s
mkdir -p %[2]s/.mvn && cd %[2]s
[ -f pom.xml ] || printf '<project xmlns="http://maven.apache.org/POM/4.0.0"><modelVersion>4.0.0</modelVersion><groupId>conformance</groupId><artifactId>app</artifactId><version>1</version></project>\n' > pom.xml
grep -qxF %[4]q .extensions 2>/dev/null || echo %[4]q >> .extensions
{ echo '<extensions>'; while IFS=: read -r g a v; do echo "<extension><groupId>$g</groupId><artifactId>$a</artifactId><version>$v</version></extension>"; done < .extensions; echo '</extensions>'; } > .mvn/extensions.xml
mvn -B -ntp %[3]s validate`, trust, appDir, settings, group+":"+artifact+":"+requirement(version))
}

// deployPlugin is the deploy plugin the client image carries.
const deployPlugin = "org.apache.maven.plugins:maven-deploy-plugin:3.1.4:deploy-file"

// publish deploys a jar holding the ref's marker to the registry, with
// Maven's own deploy goal.
func publish(ref engine.Ref) string {
	name, version := splitSpec(ref.Spec)
	group, artifact, _ := strings.Cut(name, ":")
	return fmt.Sprintf(`set -e
%[1]s
[ -e %[2]s/seed ] || { mkdir -p %[2]s && cp -r /opt/m2-seed/. %[2]s/ && touch %[2]s/seed; }
dir=%[3]s/publish-%[4]s
rm -rf "$dir" && mkdir -p "$dir" && cd "$dir"
printf '%%s' %[5]q > marker.txt && jar cf lib.jar marker.txt
mvn -B -ntp -s %[3]s/home/.m2/settings.xml %[6]s -Dfile=lib.jar -DgroupId=%[7]s -DartifactId=%[8]s -Dversion=%[9]s -Dpackaging=jar -DgeneratePom=true -DrepositoryId=kurra -Durl="$KURRA_REGISTRY_URL"`,
		trust, repo, workdir, artifact, ref.Marker, deployPlugin, group, artifact, version)
}

// HostedSigningKey implements engine.HostedSigner: the key the files
// FixturePublishedSigned deploys are signed with.
func (Adapter) HostedSigningKey() string { return fixture.MavenPublicKey() }

// deployedHere is whether a publish of ref is PUT from files made here, not
// built by mvn: a signature or a build attestation has to be made over bytes
// the harness knows.
func deployedHere(ref engine.Ref) bool {
	switch ref.Fixture {
	case engine.FixturePublishedSigned, engine.FixturePublishedBadSignature,
		engine.FixturePublishedAttested, engine.FixturePublishedBadAttestation:
		return true
	}
	return false
}

// deploymentFiles are the files a publish of ref PUTs. A build attestation is
// a file's Sigstore bundle, sent beside it as Maven Central's signing
// convention does, before the metadata that commits the version.
func deploymentFiles(ref engine.Ref) ([]fixture.MavenDeployFile, error) {
	name, version := splitSpec(ref.Spec)
	group, artifact, _ := strings.Cut(name, ":")
	switch ref.Fixture {
	case engine.FixturePublishedAttested, engine.FixturePublishedBadAttestation:
		trusted, untrusted, err := sigstoretest.Shared()
		if err != nil {
			return nil, err
		}
		authority := trusted
		if ref.Fixture == engine.FixturePublishedBadAttestation {
			authority = untrusted
		}
		// Every content file has a bundle of its own, the POM as well as the jar.
		files := fixture.MavenDeployment(group, artifact, version, fixture.MavenUnsigned)
		last := len(files) - 1
		out := append([]fixture.MavenDeployFile{}, files[:last]...)
		id := sigstoretest.DefaultIdentity
		for _, f := range files[:last] {
			sum := sha256.Sum256(f.Body)
			bundle, err := authority.Bundle(id, sigstoretest.Statement(
				fmt.Sprintf("pkg:maven/%s/%s@%s", group, artifact, version), "sha256", hex.EncodeToString(sum[:]), id))
			if err != nil {
				return nil, err
			}
			out = append(out, fixture.MavenDeployFile{Path: f.Path + ".sigstore.json", Body: bundle})
		}
		return append(out, files[last]), nil
	case engine.FixturePublishedBadSignature:
		return fixture.MavenDeployment(group, artifact, version, fixture.MavenBadSignature), nil
	}
	return fixture.MavenDeployment(group, artifact, version, fixture.MavenSigned), nil
}

// deploy PUTs the files of a deployment made here, the way Maven does: each
// file in turn, the artifact's maven-metadata.xml last, which commits the
// version. curl fails on any status above 399, so a refusal fails the command;
// it prints the status each PUT was answered.
func deploy(ref engine.Ref) string {
	files, err := deploymentFiles(ref)
	if err != nil {
		return "echo " + strconv.Quote(err.Error()) + " >&2; exit 1"
	}
	var b strings.Builder
	b.WriteString("set -e\ncd " + workdir + "\n")
	for _, f := range files {
		fmt.Fprintf(&b, "echo %s | base64 -d > deploy.bin\n", base64.StdEncoding.EncodeToString(f.Body))
		fmt.Fprintf(&b, "curl -sS --fail-with-body -w '\\nHTTP %%{http_code}\\n' --max-time 60 --cacert \"$KURRA_CA\" ${KURRA_TOKEN:+-u %s:$KURRA_TOKEN} -X PUT -T deploy.bin \"$KURRA_REGISTRY_URL/%s\"\n", engine.BasicUser, f.Path)
	}
	return b.String()
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	if op == engine.OpPublish {
		if deployedHere(ref) {
			return engine.Command{Argv: []string{"sh", "-c", deploy(ref)}, Timeout: 5 * time.Minute}
		}
		return engine.Command{Argv: []string{"sh", "-c", publish(ref)}, Timeout: 5 * time.Minute}
	}
	name, version := splitSpec(ref.Spec)
	// Java takes user.home from the password file, not $HOME.
	return engine.Command{Argv: []string{"sh", "-c", resolve("-s "+workdir+"/home/.m2/settings.xml", name, version)}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same resolution, from Maven
// Central.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	direct := fmt.Sprintf(`-s %s/direct-settings.xml`, workdir)
	script := fmt.Sprintf(`printf '<settings><localRepository>%s</localRepository></settings>\n' > %s/direct-settings.xml
%s`, repo, workdir, resolve(direct, name, version))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A jar that lists its marker is intact; a
// jar that does not read is partial. A POM alone is not a partial install: it
// is read before the jar is wanted.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	_, artifact, _ := strings.Cut(name, ":")
	jar := fmt.Sprintf("%s/%s/%s/%s-%s.jar", repo, layout(name), version, artifact, version)
	script := fmt.Sprintf(`tmp=$(mktemp -d)
if [ ! -f %[1]q ]; then echo absent
elif (cd "$tmp" && jar xf %[1]q marker.txt) 2>/dev/null && grep -qF %[2]q "$tmp/marker.txt"; then echo intact
else echo partial; fi
rm -rf "$tmp"`, jar, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{appDir + "/pom.xml", appDir + "/.mvn/extensions.xml"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "mvn -v | head -n 1 | awk '{print $3}'"}, Timeout: 60 * time.Second}
}
