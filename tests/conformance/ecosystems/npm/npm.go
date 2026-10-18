// Package npm adapts the npm CLI to the conformance engine.
package npm

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/sigstoretest"
)

// Adapter is the npm ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const workdir = "/work"

// Name implements engine.Adapter.
func (Adapter) Name() string { return "npm" }

// Clients implements engine.Adapter. Each npm major runs on the official
// Node image that ships it.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "npm", Client: "npm", Version: "10", Image: "node:22"},
		{Ecosystem: "npm", Client: "npm", Version: "11", Image: "node:24"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "npm", perm.NPMPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/npm/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "npm" }

// PublicHost implements engine.PublicHoster.
func (Adapter) PublicHost() string { return "registry.npmjs.org" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"registry.npmjs.org", "registry.yarnpkg.com"}
}

// Supports implements engine.Adapter.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAuth, engine.CapScoped, engine.CapIntegrity, engine.CapView, engine.CapReleaseTime,
		engine.CapRedirectDelivery, engine.CapTyposquat, engine.CapLockfile, engine.CapAuthBasic,
		engine.CapAudit, engine.CapAdvisory, engine.CapAttestation, engine.CapBadAttestation, engine.CapRetries429, engine.CapMetadataURLs, engine.CapValidatesMetadata, engine.CapUpstreamRefusalStatus, engine.CapListingMarker, engine.CapLockfileURLs, engine.CapLockfileRepoint, engine.CapUnpublish, engine.CapHeadArtifact, engine.CapLicense, engine.CapRegistrySignature, engine.CapExactReservations, engine.CapBadSignature, engine.CapSignedPackage, engine.CapUnsignedPackage, engine.CapPing, engine.CapPublish, engine.CapHostedAttestation:
		return true
	}
	return false
}

func resource(name, version string) engine.Resource {
	base := name[strings.LastIndex(name, "/")+1:]
	return engine.Resource{
		Metadata: "/" + name,
		Artifact: fmt.Sprintf("/%s/-/%s-%s.tgz", name, base, version),
	}
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	name := func(base string) string { return base + "-" + tag }
	single := func(base string) engine.Ref {
		n := name(base)
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{resource(n, "1.0.0")},
			Marker:    strings.TrimSpace(fixture.NPMMarker(n, "1.0.0")),
		}
	}
	fixed := func(n string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{resource(n, "1.0.0")},
			Marker:    strings.TrimSpace(fixture.NPMMarker(n, "1.0.0")),
		}
	}
	switch f {
	case engine.FixturePublishedAttested, engine.FixturePublishedBadAttestation:
		// Built here, so the attestation can name its bytes; npm publish
		// attests only from a build on a CI provider.
		n := name("conf-att")
		res := resource(n, "1.0.0")
		res.Publish, res.PublishStatus = "/"+n, http.StatusCreated
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{res},
			Marker:    strings.TrimSpace(fixture.NPMMarker(n, "1.0.0")),
		}, true
	case engine.FixturePublished:
		n := name("conf-pub")
		res := resource(n, "1.0.0")
		res.Publish, res.PublishStatus = "/"+n, http.StatusCreated
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{res},
			Marker:    "conformance-published:" + n + "@1.0.0",
		}, true
	case engine.FixtureLookalike:
		return fixed("lodahs"), true
	case engine.FixtureNearLookalike:
		return fixed("typescrpts"), true
	case engine.FixtureUnrelatedName:
		return fixed("chalk-ui"), true
	case engine.FixtureSimple:
		return single("conf-simple"), true
	case engine.FixtureScoped:
		return single("@conf/scoped"), true
	case engine.FixtureLarge:
		return single("conf-large"), true
	case engine.FixtureBadIntegrity:
		return single("conf-invalid-integrity"), true
	case engine.FixtureSigned:
		return single("conf-signed"), true
	case engine.FixtureBadSignature:
		return single("conf-bad-signature"), true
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
		r.Resources = append(r.Resources, resource(name("conf-simple"), "1.0.0"), resource(name("@conf/scoped"), "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		n := name("conf-versions")
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   strings.TrimSpace(fixture.NPMMarker(n, v)),
				Artifact: resource(n, v).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Spec:      n, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: "/" + n}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		n := name("conf-missing")
		return engine.Ref{
			Fixture:   f,
			Name:      n,
			Version:   "1.0.0",
			Spec:      n + "@1.0.0",
			Resources: []engine.Resource{{Metadata: "/" + n}},
		}, true
	}
	return engine.Ref{}, false
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	var rc strings.Builder
	fmt.Fprintf(&rc, "registry=%s\n", env.RegistryURL)
	if env.Token != "" {
		scope := fmt.Sprintf("//%s/npm/%s/:", env.Host, env.Slug)
		b64 := base64.StdEncoding.EncodeToString
		switch env.AuthStyle {
		case engine.AuthBasicPair:
			fmt.Fprintf(&rc, "%s_auth=%s\n", scope, b64([]byte(engine.BasicUser+":"+env.Token)))
		case engine.AuthBasicSplit:
			fmt.Fprintf(&rc, "%susername=%s\n%s_password=%s\n", scope, engine.BasicUser, scope, b64([]byte(env.Token)))
		default:
			fmt.Fprintf(&rc, "%s_authToken=%s\n", scope, env.Token)
		}
	}
	fmt.Fprintf(&rc, "cafile=%s\n", env.CAPath)
	// Keep the client's default retry count (so retries are observable) but
	// shorten the waits and the per-request timeout so failures resolve fast.
	rc.WriteString("audit=false\nfund=false\nupdate-notifier=false\n")
	rc.WriteString("fetch-retries=2\nfetch-retry-mintimeout=200\nfetch-retry-maxtimeout=1000\nfetch-timeout=8000\n")
	return engine.ClientSetup{
		Workdir: workdir,
		Env: map[string]string{
			"NODE_EXTRA_CA_CERTS": env.CAPath,
			"NO_COLOR":            "1",
			"KURRA_REGISTRY_URL":  strings.TrimSuffix(env.RegistryURL, "/"),
			"KURRA_TOKEN":         env.Token,
			// Commands run from other directories (a package being
			// published) must see the same registry and credentials.
			"npm_config_userconfig": workdir + "/.npmrc",
		},
		Files: []engine.File{
			{Path: workdir + "/package.json", Content: []byte(`{"name":"conformance-app","version":"1.0.0","private":true}` + "\n")},
			{Path: workdir + "/.npmrc", Content: []byte(rc.String()), Mode: 0o600},
		},
	}
}

// attestedPublish PUTs the document `npm publish --provenance` sends: the
// package's version, its tarball, and the build attestation as a second
// attachment named for it. npm only attests a build that runs on a CI provider,
// so the document is made here, with the attestation signed by an Authority of
// the suite's own, and sent with curl, which fails on any status above 399; it
// prints the status.
func attestedPublish(ref engine.Ref) (string, error) {
	trusted, untrusted, err := sigstoretest.Shared()
	if err != nil {
		return "", err
	}
	authority := trusted
	if ref.Fixture == engine.FixturePublishedBadAttestation {
		authority = untrusted
	}
	name := packageName(ref.Spec)
	version := strings.TrimPrefix(ref.Spec, name+"@")
	pub := fixture.NewNPMPublication(name, version)
	id := sigstoretest.DefaultIdentity
	bundle, err := authority.Bundle(id, sigstoretest.Statement("pkg:npm/"+name+"@"+version, "sha512", pub.SHA512Hex, id))
	if err != nil {
		return "", err
	}
	tgz := name + "-" + version + ".tgz"
	doc, err := json.Marshal(map[string]any{
		"_id":       name,
		"name":      name,
		"dist-tags": map[string]string{"latest": version},
		"versions": map[string]any{version: map[string]any{
			"name": name, "version": version,
			"dist": map[string]string{"integrity": pub.Integrity, "shasum": pub.Shasum},
		}},
		"_attachments": map[string]any{
			tgz: map[string]any{
				"content_type": "application/octet-stream",
				"data":         base64.StdEncoding.EncodeToString(pub.Tarball),
				"length":       len(pub.Tarball),
			},
			name + "-" + version + ".sigstore": map[string]any{
				"content_type": "application/vnd.dev.sigstore.bundle+json;version=0.1",
				"data":         string(bundle),
				"length":       len(bundle),
			},
		},
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`set -e
cd %s
echo %s | base64 -d > publish.json
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$NODE_EXTRA_CA_CERTS" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -X PUT --data-binary @publish.json "$KURRA_REGISTRY_URL/%s"`,
		workdir, base64.StdEncoding.EncodeToString(doc), name), nil
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	switch op {
	case engine.OpView:
		return engine.Command{Argv: []string{"npm", "view", ref.Spec, "version"}, Timeout: 90 * time.Second}
	case engine.OpCI:
		return engine.Command{Argv: []string{"npm", "ci"}, Timeout: 3 * time.Minute}
	case engine.OpPublish:
		if ref.Fixture == engine.FixturePublishedAttested || ref.Fixture == engine.FixturePublishedBadAttestation {
			script, err := attestedPublish(ref)
			if err != nil {
				script = "echo " + fmt.Sprintf("%q", err.Error()) + " >&2; exit 1"
			}
			return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 2 * time.Minute}
		}
		// A throwaway package whose MARKER is the Ref's marker, so what was
		// published can be recognised after it is installed again.
		name := packageName(ref.Spec)
		version := strings.TrimPrefix(ref.Spec, name+"@")
		dir := workdir + "/publish-" + strings.NewReplacer("/", "-", "@", "").Replace(name)
		script := fmt.Sprintf(`set -e
rm -rf %[1]q && mkdir -p %[1]q && cd %[1]q
printf '%%s\n' '{"name":"%[2]s","version":"%[3]s","main":"index.js","description":"conformance"}' > package.json
printf 'module.exports = "%[2]s";\n' > index.js
printf '%%s\n' %[4]q > MARKER
npm publish`, dir, name, version, ref.Marker)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"npm", "unpublish", ref.Spec, "--force"}, Timeout: 2 * time.Minute}
	case engine.OpAudit:
		return engine.Command{Argv: []string{"npm", "audit"}, Timeout: 2 * time.Minute}
	case engine.OpPing:
		return engine.Command{Argv: []string{"npm", "ping"}, Timeout: time.Minute}
	case engine.OpRepointLockfile:
		// Every resolved download URL in the lockfile now names the public
		// registry, as if it had been written against it.
		script := `sed -i -E 's#("resolved": ")https://[^/"]+/npm/[^/"]+/#\1https://registry.npmjs.org/#' ` + workdir + `/package-lock.json`
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
	default:
		return engine.Command{Argv: []string{"npm", "install", ref.Spec}, Timeout: 3 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter.
func (a Adapter) DirectCommand(op engine.Op, ref engine.Ref) engine.Command {
	cmd := a.Command(op, ref)
	cmd.Argv = append(cmd.Argv, "--registry=https://registry.npmjs.org/")
	return cmd
}

// packageName strips the version from a "name@version" spec.
func packageName(spec string) string {
	if i := strings.LastIndex(spec, "@"); i > 0 {
		return spec[:i]
	}
	return spec
}

// Probe implements engine.Adapter.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	dir := workdir + "/node_modules/" + packageName(ref.Spec)
	script := fmt.Sprintf(`d=%q
if [ ! -e "$d" ]; then echo absent
elif [ -f "$d/package.json" ] && [ -f "$d/index.js" ] && grep -qF %q "$d/MARKER" 2>/dev/null; then echo intact
else echo partial; fi`, dir, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{workdir + "/package.json", workdir + "/package-lock.json"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"npm", "--version"}, Timeout: 30 * time.Second}
}
