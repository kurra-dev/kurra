// Package helm adapts the helm command to the conformance engine, against a
// classic chart repository.
package helm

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

// Adapter is the Helm ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	appDir  = workdir + "/app"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "helm" }

// Clients implements engine.Adapter. The client is the current Helm.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "helm", Client: "helm", Version: "4.3", Image: "kurra-conformance-helm:4.3", Build: "helm"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "helm", perm.HelmPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/helm/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "helm" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"charts.helm.sh", "charts.bitnami.com", "ghcr.io", "github.com"}
}

// Authorization implements engine.HTTPAuthorizer: Helm sends a repository's
// credentials as HTTP Basic, the token as the password.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// Supports implements engine.Adapter. The classic repository is the shape
// driven here: its index states when a chart was created and the chart's
// digest, and charts are pulled as dependencies, which a lock file records.
// OCI charts are another shape of the same ecosystem. A chart is signed by the
// provenance file beside it, which the mirror checks against the keys it holds;
// a chart with none is unsigned. A chart is published and removed with the
// repository's ChartMuseum routes, which the client container drives with curl.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAuth, engine.CapBadSignature, engine.CapFallsBack, engine.CapIntegrity, engine.CapLockfile, engine.CapNameJudgedOnFiles,
		engine.CapPublish, engine.CapPublisherReleaseTime, engine.CapRegistrySignature, engine.CapReleaseTime, engine.CapSignedPackage,
		engine.CapTyposquat, engine.CapUnpublish, engine.CapUnsignedPackage, engine.CapWholeNameOverrides:
		return true
	}
	return false
}

// resource is the requests made for one chart version. Helm reads the index,
// then the chart at the path kurra's index rewrote its URL to.
func resource(name, version string) engine.Resource {
	artifact := fmt.Sprintf("/charts/%s/%s-%s.tgz", name, name, version)
	return engine.Resource{
		Metadata:         "/index.yaml",
		Artifact:         artifact,
		UpstreamArtifact: fmt.Sprintf("/charts/%s-%s.tgz", name, version),
		// The index answers for every chart and is served whatever it holds, so
		// a chart that is absent or refused shows at its archive.
		Entry: artifact,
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
			Marker:    fixture.HelmMarker(name, "1.0.0"),
		}
	}
	single := func(base string) engine.Ref { return ref(base + "-" + tag) }
	switch f {
	case engine.FixturePublished:
		r := single("conf-pub")
		// A hosted classic repository takes a chart on the ChartMuseum route and
		// serves it as a mirror serves one.
		r.Resources[0].Publish, r.Resources[0].PublishMethod, r.Resources[0].PublishStatus = "/api/charts", http.MethodPost, http.StatusCreated
		r.Marker = "conformance-published:" + r.Name + "@1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return ref("ingress-nginxx"), true
	case engine.FixtureNearLookalike:
		return ref("ingress-nginxxx"), true
	case engine.FixtureUnrelatedName:
		return ref("ingress-nginx-ui"), true
	case engine.FixtureSimple:
		return single("conf-simple"), true
	case engine.FixtureSigned:
		return single("conf-signed"), true
	case engine.FixtureBadSignature:
		return single("conf-badsig"), true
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
		// Charts are pulled as dependencies of a project, so a chart and the
		// chart it goes with are both its dependencies.
		r := single("conf-simple")
		with := "conf-aged-" + tag
		r.Spec = r.Name + "@1.0.0," + with + "@1.0.0"
		r.Resources = []engine.Resource{resource(r.Name, "1.0.0"), resource(with, "1.0.0")}
		return r, true
	case engine.FixtureMultiVersion:
		name := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   fixture.HelmMarker(name, v),
				Artifact: resource(name, v).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      name,
			Spec:      name, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{resource(name, "1.0.0")},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		// Listed in the index, with no archive behind it.
		name := "conf-missing-" + tag
		return engine.Ref{
			Fixture: f,
			Name:    name,
			Spec:    name + "@1.0.0",
			Resources: []engine.Resource{{
				Metadata: resource(name, "1.0.0").Artifact,
				Artifact: resource(name, "1.0.0").Artifact, UpstreamArtifact: resource(name, "1.0.0").UpstreamArtifact,
			}},
		}, true
	}
	return engine.Ref{}, false
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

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

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	return engine.ClientSetup{
		Workdir: workdir,
		Env: map[string]string{
			"HOME":                 workdir + "/home",
			"HELM_CACHE_HOME":      workdir + "/home/cache",
			"HELM_CONFIG_HOME":     workdir + "/home/config",
			"HELM_DATA_HOME":       workdir + "/home/data",
			"SSL_CERT_FILE":        env.CAPath,
			"NO_COLOR":             "1",
			"KURRA_REPO_URL":       strings.TrimSuffix(env.RegistryURL, "/"),
			"KURRA_REPO_TOKEN":     env.Token,
			"HELM_REPOSITORY_NAME": "kurra",
		},
	}
}

// spec is one dependency a project names: a chart and the version it wants.
type spec struct{ name, version string }

// specs splits a Spec ("name@1.0.0" or "a@1.0.0,b@1.0.0"); an unpinned name
// means any version.
func specs(s string) []spec {
	var out []spec
	for _, part := range strings.Split(s, ",") {
		name, version, ok := strings.Cut(part, "@")
		if !ok {
			version = "*"
		}
		out = append(out, spec{name, version})
	}
	return out
}

// addRepo makes the repository known to helm, with the credentials a
// dependency update takes from it.
const addRepo = `if [ -n "$KURRA_REPO_TOKEN" ]; then helm repo add kurra "$KURRA_REPO_URL" --username conformance --password "$KURRA_REPO_TOKEN" --force-update >/dev/null; else helm repo add kurra "$KURRA_REPO_URL" --force-update >/dev/null; fi`

// install adds the dependencies to the project and has helm pull them.
func install(specs []spec) string {
	var deps strings.Builder
	for _, s := range specs {
		fmt.Fprintf(&deps, "%s|%s\n", s.name, s.version)
	}
	return fmt.Sprintf(`set -e
mkdir -p %[1]s && cd %[1]s
touch .deps
printf '%%b' %[2]q | while IFS='|' read -r n v; do [ -n "$n" ] || continue; grep -v "^$n|" .deps > .deps.new || true; echo "$n|$v" >> .deps.new; mv .deps.new .deps; done
{
  printf 'apiVersion: v2\nname: app\nversion: 0.1.0\ndependencies:\n'
  while IFS='|' read -r n v; do
    printf -- '- name: %%s\n  version: "%%s"\n  repository: "%%s"\n' "$n" "$v" "$KURRA_REPO_URL"
  done < .deps
} > Chart.yaml
%[3]s
helm dependency update`, appDir, deps.String(), addRepo)
}

// upload packages a chart that holds marker in its description and uploads it
// to the repository. curl fails on any status above 399, so a refusal fails
// the command.
func upload(name, version, marker string) string {
	return fmt.Sprintf(`set -e
dir=/work/upload && rm -rf "$dir" && mkdir -p "$dir/%[1]s" && cd "$dir"
printf 'apiVersion: v2\nname: %[1]s\nversion: %[2]s\ndescription: %%s\n' %[3]q > %[1]s/Chart.yaml
helm package %[1]s >/dev/null
curl -sS --fail-with-body --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_REPO_TOKEN" -F chart=@%[1]s-%[2]s.tgz "$KURRA_REPO_URL/api/charts"`, name, version, marker)
}

// remove takes a chart version out of the repository.
func remove(name, version string) string {
	return fmt.Sprintf(`curl -sS --fail-with-body --max-time 60 --cacert "$SSL_CERT_FILE" -X DELETE -H "Authorization: Bearer $KURRA_REPO_TOKEN" "$KURRA_REPO_URL/api/charts/%s/%s"`, name, version)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	switch op {
	case engine.OpPublish, engine.OpUnpublish:
		s := specs(ref.Spec)[0]
		script := upload(s.name, s.version, ref.Marker)
		if op == engine.OpUnpublish {
			script = remove(s.name, s.version)
		}
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 2 * time.Minute}
	}
	if op == engine.OpCI {
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf("set -e\ncd %s\nrm -rf charts\n%s\nhelm dependency build", appDir, addRepo)}, Timeout: 5 * time.Minute}
	}
	return engine.Command{Argv: []string{"sh", "-c", install(specs(ref.Spec))}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same dependency, from a public
// repository.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	script := "export KURRA_REPO_URL=https://charts.bitnami.com/bitnami KURRA_REPO_TOKEN=x\n" + install(specs(ref.Spec))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A pulled chart is a .tgz in the project's
// charts directory whose Chart.yaml carries the marker.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	s := specs(ref.Spec)[0]
	file := fmt.Sprintf("%s/charts/%s-%s.tgz", appDir, s.name, s.version)
	script := fmt.Sprintf(`if [ ! -f %[1]q ]; then echo absent
elif tar -xzOf %[1]q %[2]s/Chart.yaml 2>/dev/null | grep -qF %[3]q; then echo intact
else echo partial; fi`, file, s.name, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{appDir + "/Chart.yaml", appDir + "/Chart.lock", appDir + "/.deps"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "helm version --short | sed 's/^v//'"}, Timeout: 60 * time.Second}
}
