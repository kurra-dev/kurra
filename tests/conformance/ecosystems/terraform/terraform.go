// Package terraform adapts the terraform command to the conformance engine.
package terraform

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
)

// Adapter is the Terraform ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	appDir  = workdir + "/app"
	arch    = "amd64"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "terraform" }

// Clients implements engine.Adapter. The client is the current Terraform.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "terraform", Client: "terraform", Version: "1.16", Image: "kurra-conformance-terraform:1.16", Build: "terraform"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "terraform", perm.TerraformPull }

// HostAddressed implements engine.HostAddressed: a Terraform registry is
// reached by its own hostname.
func (Adapter) HostAddressed() bool { return true }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(string) string { return "" }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "terraform" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"registry.terraform.io", "releases.hashicorp.com", "registry.opentofu.org"}
}

// ReservationPattern implements engine.ReservationNamer: a Terraform
// reservation covers a namespace.
func (Adapter) ReservationPattern(name string) string {
	ns, _, _ := strings.Cut(address(name), "/")
	return ns
}

// address is the address a configuration uses for a package named as kurra
// names it ("providers/ns/type", "modules/ns/name/system").
func address(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, "providers/"), "modules/")
}

// Supports implements engine.Adapter. Terraform has no command to publish:
// modules and providers reach a hosted registry through the admin API, which
// the client container drives with curl. The scenarios publish providers.
// Neither registry protocol has a flag for a version, advisories or licenses.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAuth, engine.CapBadSignature, engine.CapFallsBack, engine.CapIntegrity, engine.CapLockfile,
		engine.CapNoRevalidation, engine.CapPublish, engine.CapRedirectDelivery, engine.CapRegistrySignature, engine.CapReleaseTime,
		engine.CapSignedPackage, engine.CapTyposquat, engine.CapUnpublish, engine.CapVerifiesBeforeStoring:
		return true
	}
	return false
}

// provider is the requests made for one provider version. The version list is
// the live-proxied document; the archive's path ends in the token its
// download answer issues.
func provider(name, version string) engine.Resource {
	ns, typ, _ := strings.Cut(name, "/")
	return engine.Resource{
		Metadata:         fmt.Sprintf("/terraform/providers/v1/%s/%s/versions", ns, typ),
		Artifact:         fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/linux/%s/*", ns, typ, version, arch),
		UpstreamArtifact: fmt.Sprintf("/files/providers/%s/%s/%s/terraform-provider-%s_%s_linux_%s.zip", ns, typ, version, typ, version, arch),
	}
}

// module is the requests made for one module version.
func module(name, version string) engine.Resource {
	return engine.Resource{
		Metadata:         fmt.Sprintf("/terraform/modules/v1/%s/versions", name),
		Artifact:         fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/*", name, version),
		UpstreamArtifact: fmt.Sprintf("/files/modules/%s/%s.tar.gz", name, version),
	}
}

// resourceOf is the resource of name, a provider (namespace/type) or a
// module (namespace/name/system).
func resourceOf(name, version string) engine.Resource {
	if strings.Count(name, "/") == 2 {
		return module(name, version)
	}
	return provider(name, version)
}

// ResolveArtifact implements engine.ArtifactResolver: the archive path is
// read from the download answer of its version.
func (Adapter) ResolveArtifact(c *engine.Ctx, pattern string) (string, error) {
	var doc string
	field := "download_url"
	switch {
	case strings.HasPrefix(pattern, "/terraform/providers/v1/archive/"):
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(pattern, "/terraform/providers/v1/archive/"), "/*"), "/")
		switch {
		case len(parts) == 4 && parts[3] == "shasums":
			// A provider version's SHA256SUMS, the first file a client reads.
			doc = fmt.Sprintf("/terraform/providers/v1/%s/%s/%s/download/linux/%s", parts[0], parts[1], parts[2], arch)
			field = "shasums_url"
		case len(parts) == 5:
			doc = fmt.Sprintf("/terraform/providers/v1/%s/%s/%s/download/%s/%s", parts[0], parts[1], parts[2], parts[3], parts[4])
		default:
			return "", fmt.Errorf("unexpected provider archive pattern %q", pattern)
		}
	case strings.HasPrefix(pattern, "/terraform/modules/v1/archive/"):
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(pattern, "/terraform/modules/v1/archive/"), "/*"), "/")
		if len(parts) != 4 {
			return "", fmt.Errorf("unexpected module archive pattern %q", pattern)
		}
		doc = fmt.Sprintf("/terraform/modules/v1/%s/%s/%s/%s/download", parts[0], parts[1], parts[2], parts[3])
	default:
		return "", fmt.Errorf("no archive resolution for %q", pattern)
	}
	run := c.HTTP(engine.HTTPRequest{Path: doc, Body: true})
	if run.HTTP == nil {
		return "", fmt.Errorf("no answer for %s", doc)
	}
	switch run.HTTP.Status {
	case http.StatusOK:
		var out map[string]any
		if err := json.Unmarshal([]byte(run.HTTP.Body[strings.Index(run.HTTP.Body, "{"):]), &out); err != nil {
			return "", fmt.Errorf("%s is not JSON: %v", doc, err)
		}
		url, _ := out[field].(string)
		if url == "" {
			return "", fmt.Errorf("%s names no %s", doc, field)
		}
		return strings.SplitN(url, "?", 2)[0], nil
	case http.StatusNoContent:
		get := run.HTTP.Header("X-Terraform-Get")
		if get == "" {
			return "", fmt.Errorf("%s sent no X-Terraform-Get", doc)
		}
		return strings.SplitN(get, "?", 2)[0], nil
	}
	// The download answer was refused (a reserved namespace, a disabled
	// ecosystem), so no file's address was issued; its refusal is the file's.
	return doc, nil
}

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
	ns := "conf-" + tag
	prov := func(name string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      "providers/" + name,
			Version:   "1.0.0",
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{provider(name, "1.0.0")},
			Marker:    fixture.TFProviderMarker(strings.Split(name, "/")[0], strings.Split(name, "/")[1], "1.0.0"),
		}
	}
	mod := func(name string) engine.Ref {
		p := strings.Split(name, "/")
		return engine.Ref{
			Fixture:   f,
			Name:      "modules/" + name,
			Version:   "1.0.0",
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{module(name, "1.0.0")},
			Marker:    fixture.TFModuleMarker(p[0], p[1], p[2], "1.0.0"),
		}
	}
	switch f {
	case engine.FixturePublished:
		r := prov("conf-pub-" + tag + "/lib")
		// A mirror's catalog names a provider providers/namespace/type under
		// terraform; a hosted registry's names it namespace/type under an
		// ecosystem of its own.
		r.HostedName, r.HostedEcosystem = "conf-pub-"+tag+"/lib", "terraform-providers-published"
		// A hosted registry takes the provider on the admin API and serves it
		// as a mirror does.
		res := &r.Resources[0]
		res.Publish, res.PublishAdmin = "/api/v1/tenants/{tenant}/registries/{registry}/terraform-providers", true
		res.PublishMethod, res.PublishStatus = "POST", http.StatusCreated
		r.Marker = "conformance-published:conf-pub-" + tag + "/lib@1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return prov("hashicorpp/azurerm"), true
	case engine.FixtureNearLookalike:
		return prov("hashicorppp/azurerm"), true
	case engine.FixtureUnrelatedName:
		return prov("hashi-ui/azurerm"), true
	case engine.FixtureSimple, engine.FixtureSigned:
		// Every provider is signed: a client installs nothing else.
		return prov(ns + "/simple"), true
	case engine.FixtureBadSignature:
		return prov(ns + "/badsig"), true
	case engine.FixtureBadIntegrity:
		return prov(ns + "/invalid-integrity"), true
	case engine.FixtureFresh:
		return prov(ns + "/fresh"), true
	case engine.FixtureAged:
		return prov(ns + "/aged"), true
	case engine.FixtureNoReleaseTime:
		return prov(ns + "/notime"), true
	case engine.FixtureLarge:
		return mod("conf-b-" + tag + "/large/aws"), true
	case engine.FixtureTransitive:
		r := mod(ns + "/transitive/aws")
		// The module needs the provider conf-<tag>/simple.
		r.Resources = append(r.Resources, provider(ns+"/simple", "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		name := ns + "/versions"
		release := func(v string, fresh bool) engine.Release {
			p := strings.Split(name, "/")
			return engine.Release{
				Version: v,
				Marker:  fixture.TFProviderMarker(p[0], p[1], v),
				// A refused version is turned away at its SHA256SUMS, the first
				// file a client reads.
				Artifact: fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/shasums/*", p[0], p[1], v),
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      "providers/" + name,
			Spec:      name, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{provider(name, "1.0.0")},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		name := ns + "/missing"
		return engine.Ref{
			Fixture:   f,
			Name:      "providers/" + name,
			Spec:      name + "@1.0.0",
			Resources: []engine.Resource{provider(name, "1.0.0")},
		}, true
	}
	return engine.Ref{}, false
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

// PrepareHosted implements engine.HostedPreparer: a hosted registry takes a
// provider only when its SHA256SUMS verifies against a key the registry holds.
func (Adapter) PrepareHosted(c *engine.Ctx, registryID string) {
	c.Admin("POST", "/registries/"+registryID+"/signing-keys", map[string]any{
		"key_type": "openpgp", "label": "conformance", "public_key": fixture.TFPublishKey(),
	}, nil)
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	vars := map[string]string{
		"HOME":                workdir + "/home",
		"TF_CLI_CONFIG_FILE":  workdir + "/home/.terraformrc",
		"TF_IN_AUTOMATION":    "1",
		"TF_INPUT":            "0",
		"CHECKPOINT_DISABLE":  "1",
		"SSL_CERT_FILE":       env.CAPath,
		"NO_COLOR":            "1",
		"KURRA_TF_HOST":       env.Host,
		"KURRA_TF_API":        env.AdminURL + "/registries/" + env.RegistryID + "/terraform-providers",
		"KURRA_TOKEN":         env.Token,
		"TF_PLUGIN_CACHE_DIR": "",
	}
	delete(vars, "TF_PLUGIN_CACHE_DIR")
	rc := "# terraform CLI configuration\n"
	if env.Token != "" {
		rc += fmt.Sprintf("credentials %q {\n  token = %q\n}\n", env.Host, env.Token)
	}
	return engine.ClientSetup{Workdir: workdir, Env: vars, Files: []engine.File{{Path: workdir + "/home/.terraformrc", Content: []byte(rc), Mode: 0o600}}}
}

// splitSpec splits "name@version" into the address and the version; an
// unpinned spec means any version.
func splitSpec(spec string) (name, version string) {
	if name, version, ok := strings.Cut(spec, "@"); ok {
		return address(name), version
	}
	return address(spec), ""
}

// configure adds name (at version) to the app's requirements and rewrites its
// configuration from all of them.
func configure(name, version string) string {
	return fmt.Sprintf(`mkdir -p %[1]s && cd %[1]s
touch .requirements
grep -v "^%[3]s|" .requirements > .requirements.new || true
echo %[2]q >> .requirements.new
mv .requirements.new .requirements
{
  echo 'terraform {'; echo '  required_providers {'
  while IFS='|' read -r n v; do
    case "$n" in */*/*) continue ;; esac
    t="${n#*/}"
    echo "    $t = {"; echo "      source = \"$KURRA_TF_HOST/$n\""
    [ -n "$v" ] && echo "      version = \"= $v\""
    echo "    }"
  done < .requirements
  echo '  }'; echo '}'
  while IFS='|' read -r n v; do
    case "$n" in */*/*) ;; *) continue ;; esac
    m="${n#*/}"; m="${m%%%%/*}"
    echo "module \"$m\" {"; echo "  source = \"$KURRA_TF_HOST/$n\""
    [ -n "$v" ] && echo "  version = \"$v\""
    echo "}"
  done < .requirements
} > main.tf`, appDir, name+"|"+version, name)
}

// upload builds the provider name at version, with marker in its binary and its
// SHA256SUMS signed, and uploads it with the admin API. The files are made here
// and sent as text, because the client container holds no key to sign with.
// curl fails on any status above 399, so a refusal fails the command; it prints
// the status it was answered.
func upload(name, version, marker string) string {
	ns, typ, _ := strings.Cut(name, "/")
	p := fixture.NewTFPublishedProvider(typ, version, marker)
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf(`set -e
dir=/work/upload && rm -rf "$dir" && mkdir -p "$dir" && cd "$dir"
echo %[1]s | base64 -d > %[2]s
echo %[3]s | base64 -d > SHA256SUMS
echo %[4]s | base64 -d > SHA256SUMS.sig
curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -F namespace=%[5]s -F type=%[6]s -F version=%[7]s -F shasums=@SHA256SUMS -F shasums_sig=@SHA256SUMS.sig -F package=@%[2]s "$KURRA_TF_API"`,
		b64(p.Zip), p.ZipName, b64(p.Shasums), b64(p.Signature), ns, typ, version)
}

// remove takes a provider version out of the registry with the admin API.
func remove(name, version string) string {
	ns, typ, _ := strings.Cut(name, "/")
	return fmt.Sprintf(`curl -sS --fail-with-body -w '\nHTTP %%{http_code}\n' --max-time 60 --cacert "$SSL_CERT_FILE" -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' -d '{"namespace":%[1]q,"type":%[2]q,"version":%[3]q}' "$KURRA_TF_API/remove"`, ns, typ, version)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", upload(name, version, ref.Marker)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		return engine.Command{Argv: []string{"sh", "-c", remove(name, version)}, Timeout: 2 * time.Minute}
	}
	if op == engine.OpCI {
		return engine.Command{Argv: []string{"sh", "-c", fmt.Sprintf("set -e; cd %s; rm -rf .terraform; terraform init -input=false -lockfile=readonly", appDir)}, Timeout: 5 * time.Minute}
	}
	// A project of modules alone gets no lock file; an empty one stands for it.
	script := fmt.Sprintf("set -e\n%s\nterraform init -input=false\n[ -f .terraform.lock.hcl ] || : > .terraform.lock.hcl", configure(name, version))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same requirement, from the
// public registry.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	script := fmt.Sprintf("set -e\nexport KURRA_TF_HOST=registry.terraform.io\n%s\nterraform init -input=false", configure(name, version))
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. An installed provider's binary, or a
// module's files, carry the marker; a provider directory without them is
// partial.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	name, version := splitSpec(ref.Spec)
	var script string
	if parts := strings.Split(name, "/"); len(parts) == 3 {
		script = fmt.Sprintf(`d=%[1]s/.terraform/modules/%[2]s
if [ ! -d "$d" ]; then echo absent
elif grep -qF %[3]q "$d/marker.txt" 2>/dev/null; then echo intact
else echo partial; fi`, appDir, parts[1], ref.Marker)
	} else {
		script = fmt.Sprintf(`d=$(ls -d %[1]s/.terraform/providers/*/%[2]s/%[3]s/%[4]s 2>/dev/null | head -n 1)
if [ -z "$d" ]; then echo absent
elif grep -qF %[5]q "$d"/linux_%[6]s/terraform-provider-%[3]s_v%[4]s 2>/dev/null; then echo intact
else echo partial; fi`, appDir, strings.Split(name, "/")[0], strings.Split(name, "/")[1], version, ref.Marker, arch)
	}
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{appDir + "/main.tf", appDir + "/.terraform.lock.hcl", appDir + "/.requirements"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "terraform version | head -n 1 | sed 's/^Terraform v//'"}, Timeout: 60 * time.Second}
}
