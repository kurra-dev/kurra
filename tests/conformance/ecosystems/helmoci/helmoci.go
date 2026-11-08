// Package helmoci adapts the helm command to the conformance engine against a
// Helm registry in its OCI view: charts kept as OCI artifacts on a hostname of
// the registry's own, pulled with helm pull oci://.
package helmoci

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the Helm OCI ecosystem adapter.
type Adapter struct{}

var (
	_ engine.Adapter        = Adapter{}
	_ engine.MirrorSettings = Adapter{}
)

const (
	workdir = "/work"
	outDir  = workdir + "/out"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "helm-oci" }

// Clients implements engine.Adapter. The client is the current Helm, the one
// the classic repository adapter runs.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "helm-oci", Client: "helm", Version: "4.3", Image: "kurra-conformance-helm:4.3", Build: "helm"},
	}
}

// Mirror implements engine.Adapter: the registries are Helm registries, here
// with the OCI view.
func (Adapter) Mirror() (string, string) { return "helm", perm.HelmPull }

// MirrorSettings implements engine.MirrorSettings: the OCI view is what gives a
// Helm registry a hostname.
func (Adapter) MirrorSettings() map[string]any { return map[string]any{"oci": true} }

// HostAddressed implements engine.HostAddressed: an OCI registry is reached by
// its own hostname.
func (Adapter) HostAddressed() bool { return true }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(string) string { return "" }

// FixtureMode implements engine.Adapter: the upstream is an OCI registry.
func (Adapter) FixtureMode() string { return "oci" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"registry-1.docker.io", "auth.docker.io", "index.docker.io", "ghcr.io", "quay.io"}
}

// Authorization implements engine.HTTPAuthorizer: a registry takes the token as
// the password of Basic credentials, as helm registry login sends them.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// ReservationPattern implements engine.ReservationNamer: a Helm reservation
// covers chart names under a prefix, and a chart is named by the last element
// of its repository.
func (Adapter) ReservationPattern(name string) string { return path.Base(name) }

// Supports implements engine.Adapter. A chart is a manifest and a layer, which
// the client checks against the digest the manifest states. Its provenance
// layer is judged under the registry signature policy, against the keys
// registered on the mirror. Its cosign signature is judged under the build
// attestation policy; one that verifies is by the suite's own Sigstore, which a
// mirror trusts only once the organization sets its trust root.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAttestation, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadAttestation, engine.CapBadSignature, engine.CapFallsBack,
		engine.CapIntegrity, engine.CapNameJudgedOnFiles, engine.CapOrgTrustRoot, engine.CapRedirectDelivery, engine.CapRegistrySignature,
		engine.CapSignedPackage, engine.CapTokenChallenge, engine.CapTyposquat, engine.CapUnsignedPackage, engine.CapUpstreamRefusalAs403,
		engine.CapWholeNameOverrides:
		return true
	}
	return false
}

// PrepareFixture implements engine.FixturePreparer: a chart whose provenance is
// signed with the repository key is verified against the key the registry is
// given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	if f != engine.FixtureSigned && f != engine.FixtureBadSignature {
		return
	}
	c.Once("helm-signing-key", func() {
		c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
			"key_type": "openpgp", "label": "conformance", "public_key": fixture.HelmPublicKey(),
		}, nil)
	})
}

// resource is the requests made for one chart: its manifest by tag, which is
// live; its layer by digest, which is what is cached and redirected; and its
// manifest by digest, which the policies about a version judge.
func resource(repo string) engine.Resource {
	res := engine.Resource{Metadata: fmt.Sprintf("/v2/%s/manifests/%s", repo, fixture.OCITag)}
	if b, ok := fixture.OCIBuiltFor(repo); ok {
		res.Artifact = fmt.Sprintf("/v2/%s/blobs/%s", repo, b.LayerDigest)
		res.Manifest = fmt.Sprintf("/v2/%s/manifests/%s", repo, b.ManifestDigest)
	} else {
		res.Artifact = res.Metadata
	}
	return res
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(repo string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      repo,
			Spec:      repo + "@" + fixture.OCITag,
			Resources: []engine.Resource{resource(repo)},
			Marker:    fixture.OCIMarker(repo),
		}
	}
	ns := "conf-" + tag
	switch f {
	case engine.FixtureLookalike:
		return ref(fixture.OCIChartLookalikes()[0]), true
	case engine.FixtureNearLookalike:
		return ref(fixture.OCIChartLookalikes()[1]), true
	case engine.FixtureUnrelatedName:
		return ref(fixture.OCIChartLookalikes()[2]), true
	case engine.FixtureSimple:
		return ref(ns + "/hsimple"), true
	case engine.FixtureLarge:
		return ref("conf-b-" + tag + "/hlarge"), true
	case engine.FixtureBadIntegrity:
		return ref(ns + "/hinvalid-integrity"), true
	case engine.FixtureBadAttestation:
		return ref(ns + "/hbadsig"), true
	case engine.FixtureAttested:
		return ref(ns + "/hsigned"), true
	case engine.FixtureSigned:
		return ref(ns + "/hprov"), true
	case engine.FixtureBadSignature:
		return ref(ns + "/hbadprov"), true
	case engine.FixtureTransitive:
		// Charts stand alone; a chart and the one it goes with are pulled
		// together.
		r := ref(ns + "/hsimple")
		with := ns + "/hother"
		r.Spec = r.Name + "@" + fixture.OCITag + "," + with + "@" + fixture.OCITag
		r.Resources = []engine.Resource{resource(r.Name), resource(with)}
		return r, true
	case engine.FixtureMissing:
		return ref(ns + "/hmissing"), true
	}
	return engine.Ref{}, false
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	return engine.ClientSetup{
		Workdir: workdir,
		Env: map[string]string{
			"HOME":                 workdir + "/home",
			"HELM_CACHE_HOME":      workdir + "/home/cache",
			"HELM_CONFIG_HOME":     workdir + "/home/config",
			"HELM_DATA_HOME":       workdir + "/home/data",
			"HELM_REGISTRY_CONFIG": workdir + "/home/config/registry.json",
			"SSL_CERT_FILE":        env.CAPath,
			"NO_COLOR":             "1",
			"KURRA_OCI_HOST":       env.Host,
			"KURRA_OCI_TOKEN":      env.Token,
		},
	}
}

// chart is one chart a spec names.
type chart struct{ repo, version string }

func charts(spec string) []chart {
	var out []chart
	for _, part := range strings.Split(spec, ",") {
		repo, version, ok := strings.Cut(part, "@")
		if !ok {
			version = fixture.OCITag
		}
		out = append(out, chart{repo, version})
	}
	return out
}

// file is the archive helm pull saves a chart as.
func (c chart) file() string {
	return fmt.Sprintf("%s/%s-%s.tgz", outDir, path.Base(c.repo), c.version)
}

// pull logs in when there is a token, then pulls each chart at its version.
func pull(host string, cs []chart, authenticated bool) string {
	var b strings.Builder
	b.WriteString("set -e\nmkdir -p " + workdir + "/home/config " + outDir + " && cd " + outDir + "\n")
	if authenticated {
		fmt.Fprintf(&b, "[ -z \"$KURRA_OCI_TOKEN\" ] || helm registry login %s --username conformance --password \"$KURRA_OCI_TOKEN\" --ca-file \"$SSL_CERT_FILE\" >/dev/null\n", host)
	}
	for _, c := range cs {
		fmt.Fprintf(&b, "helm pull oci://%s/%s --version %s --destination %s --ca-file \"$SSL_CERT_FILE\"\n", host, c.repo, c.version, outDir)
	}
	return b.String()
}

// Command implements engine.Adapter.
func (Adapter) Command(_ engine.Op, ref engine.Ref) engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", pull("$KURRA_OCI_HOST", charts(ref.Spec), true)}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same pull, from a public OCI
// registry.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", pull("registry-1.docker.io/bitnamicharts", []chart{{path.Base(charts(ref.Spec)[0].repo), fixture.OCITag}}, false)}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A pulled chart is an archive whose Chart.yaml
// carries the marker; an archive without it is partial.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	c := charts(ref.Spec)[0]
	script := fmt.Sprintf(`f=%[1]q
if [ ! -f "$f" ]; then echo absent
elif tar -xzOf "$f" %[2]s/Chart.yaml 2>/dev/null | grep -qF %[3]q; then echo intact
else echo partial; fi`, c.file(), path.Base(c.repo), ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter: a pulled chart has no project of its
// own.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "helm version --short | sed 's/^v//' | cut -d+ -f1"}, Timeout: 60 * time.Second}
}
