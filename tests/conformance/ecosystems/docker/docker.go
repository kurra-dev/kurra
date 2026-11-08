// Package docker adapts skopeo to the conformance engine, against registries
// that speak the OCI distribution spec.
package docker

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

// Adapter is the Docker ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	outDir  = workdir + "/out"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "docker" }

// Clients implements engine.Adapter. The client is the current skopeo, which
// pulls and pushes images as docker, podman and containerd do.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "docker", Client: "skopeo", Version: "1.22", Image: "kurra-conformance-skopeo:1.22", Build: "skopeo"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "docker", perm.DockerPull }

// HostAddressed implements engine.HostAddressed: a Docker registry is reached
// by its own hostname.
func (Adapter) HostAddressed() bool { return true }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(string) string { return "" }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "oci" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"registry-1.docker.io", "auth.docker.io", "index.docker.io", "ghcr.io", "quay.io"}
}

// Authorization implements engine.HTTPAuthorizer: a registry takes the token
// as the password of Basic credentials, as `docker login` sends them.
func (Adapter) Authorization(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(engine.BasicUser+":"+token))
}

// ReservationPattern implements engine.ReservationNamer: a reservation covers
// repository names under a prefix, and the namespace is the prefix a scenario
// owns.
func (Adapter) ReservationPattern(name string) string {
	ns, _, _ := strings.Cut(name, "/")
	return ns
}

// Supports implements engine.Adapter. Images are pulled by the digest their
// tag resolves to. An image's registry signature is a cosign signature made
// with a key registered on the mirror, found as a signature image or, in
// cosign's bundle format, as an OCI referrer, or a Notation signature by a
// certificate registered on the mirror. Its keyless cosign signature is
// judged under the build attestation policy; one that verifies is by the
// suite's own Sigstore, which a mirror trusts only once the organization sets
// its trust root. An image is pushed and its tag deleted with skopeo; a tag can
// be pushed again.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAttestation, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadAttestation, engine.CapBadSignature, engine.CapFallsBack,
		engine.CapIntegrity, engine.CapMutableVersions, engine.CapNameJudgedOnFiles, engine.CapNotationSignature, engine.CapOrgTrustRoot, engine.CapPublish,
		engine.CapRedirectDelivery, engine.CapReferrerSignature, engine.CapRegistrySignature, engine.CapSignedPackage, engine.CapTokenChallenge,
		engine.CapTyposquat, engine.CapUnpublish, engine.CapUnsignedPackage, engine.CapUpstreamRefusalAs403, engine.CapWholeNameOverrides:
		return true
	}
	return false
}

// PrepareFixture implements engine.FixturePreparer: an image signed with the
// suite's cosign key is verified against the key the mirror is given, and one
// signed with Notation against the certificate it is given.
func (Adapter) PrepareFixture(c *engine.Ctx, f engine.Fixture) {
	switch f {
	case engine.FixtureSigned, engine.FixtureBadSignature, engine.FixtureBundleSigned, engine.FixtureBundleWrongKey:
		c.Once("docker-cosign-key", func() {
			c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
				"key_type": "cosign", "label": "conformance", "public_key": fixture.CosignPublicKey(),
			}, nil)
		})
	case engine.FixtureNotationSigned, engine.FixtureNotationOther:
		c.Once("docker-notation-ca", func() {
			c.Admin("POST", "/registries/"+c.Registry.ID+"/signing-keys", map[string]any{
				"key_type": "notation", "label": "conformance", "public_key": fixture.NotationCACertificate(),
			}, nil)
		})
	}
}

// resource is the requests made for one image: its manifest by tag, which is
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

func (a Adapter) fixtures(f engine.Fixture, tag string) (engine.Ref, bool) {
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
	case engine.FixturePublished:
		repo := ns + "-pub/lib"
		r := ref(repo)
		// A client pushes an image to a hosted registry; the last request of the
		// push is the manifest by tag. The image is not one the fixture
		// registry serves, so its layer is asked for by the manifest's tag.
		r.Resources[0].Publish, r.Resources[0].PublishMethod, r.Resources[0].PublishStatus = r.Resources[0].Metadata, http.MethodPut, http.StatusCreated
		r.Marker = "conformance-published:" + repo + ":" + fixture.OCITag
		return r, true
	case engine.FixtureLookalike:
		return ref("postgress"), true
	case engine.FixtureNearLookalike:
		return ref("postgresss"), true
	case engine.FixtureUnrelatedName:
		return ref("postgres-ui"), true
	case engine.FixtureSimple:
		return ref(ns + "/simple"), true
	case engine.FixtureLarge:
		return ref("conf-b-" + tag + "/large"), true
	case engine.FixtureBadIntegrity:
		return ref(ns + "/invalid-integrity"), true
	case engine.FixtureBadAttestation:
		return ref(ns + "/badsig"), true
	case engine.FixtureAttested:
		return ref(ns + "/signed"), true
	case engine.FixtureSigned:
		return ref(ns + "/keysigned"), true
	case engine.FixtureBadSignature:
		return ref(ns + "/wrongkey"), true
	case engine.FixtureBundleSigned:
		return ref(ns + "/keybundle"), true
	case engine.FixtureBundleWrongKey:
		return ref(ns + "/wrongkeybundle"), true
	case engine.FixtureBundleAttested:
		return ref(ns + "/bundlesigned"), true
	case engine.FixtureNotationSigned:
		return ref(ns + "/notation"), true
	case engine.FixtureNotationOther:
		return ref(ns + "/notationother"), true
	case engine.FixtureTransitive:
		// Images stand alone; an image and the one it goes with are pulled
		// together.
		r := ref(ns + "/simple")
		with := ns + "/other"
		r.Spec = r.Name + "@" + fixture.OCITag + "," + with + "@" + fixture.OCITag
		r.Resources = []engine.Resource{resource(r.Name), resource(with)}
		return r, true
	case engine.FixtureMissing:
		return ref(ns + "/missing"), true
	}
	return engine.Ref{}, false
}

// Fixture implements engine.Adapter.
func (a Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) { return a.fixtures(f, tag) }

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	return engine.ClientSetup{
		Workdir: workdir,
		Env: map[string]string{
			"HOME":            workdir + "/home",
			"SSL_CERT_FILE":   env.CAPath,
			"NO_COLOR":        "1",
			"KURRA_OCI_HOST":  env.Host,
			"KURRA_OCI_TOKEN": env.Token,
		},
	}
}

// image is one image a spec names.
type image struct{ repo, tag string }

func images(spec string) []image {
	var out []image
	for _, part := range strings.Split(spec, ",") {
		repo, tag, ok := strings.Cut(part, "@")
		if !ok {
			tag = fixture.OCITag
		}
		out = append(out, image{repo, tag})
	}
	return out
}

// flat is the directory name an image is saved under.
func flat(repo string) string { return strings.ReplaceAll(repo, "/", "_") }

// The skopeo flags that carry the registry credentials, when the client has
// any: inspect names them differently from copy.
const (
	inspectCreds = `${KURRA_OCI_TOKEN:+--creds conformance:$KURRA_OCI_TOKEN}`
	copyCreds    = `${KURRA_OCI_TOKEN:+--src-creds conformance:$KURRA_OCI_TOKEN}`
)

// pull resolves each image's tag to the digest it names and copies the image
// by that digest, as a client does that pins what it pulled.
func pull(host string, imgs []image, authenticated bool) string {
	inspect, copyFlag := "", ""
	if authenticated {
		inspect, copyFlag = inspectCreds, copyCreds
	}
	var b strings.Builder
	b.WriteString("set -e\nmkdir -p " + outDir + " && cd " + outDir + "\n")
	for _, im := range imgs {
		ref := host + "/" + im.repo
		fmt.Fprintf(&b, `skopeo inspect --raw %[1]s docker://%[3]s:%[4]s > %[5]s.manifest
digest=$(skopeo manifest-digest %[5]s.manifest)
rm -rf %[5]s
skopeo copy %[2]s docker://%[3]s@$digest oci:%[5]s:%[4]s
`, inspect, copyFlag, ref, im.tag, flat(im.repo))
	}
	return b.String()
}

// push copies an image whose layer holds marker to the registry. The harness
// builds the image as an OCI layout and the container unpacks it, so no
// container runtime is needed to make one.
func push(repo, tag, marker string) string {
	layout := fixture.OCILayout(fixture.OCIBuildMarked(fixture.OCIImage{Repo: repo}, marker), tag)
	return fmt.Sprintf(`set -e
dir=/work/push && rm -rf "$dir" && mkdir -p "$dir" && cd "$dir"
echo %[1]s | base64 -d | tar -xz
skopeo copy --dest-creds "conformance:$KURRA_OCI_TOKEN" oci:"$dir":%[2]s docker://"$KURRA_OCI_HOST"/%[3]s:%[2]s`,
		base64.StdEncoding.EncodeToString(layout), tag, repo)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	im := images(ref.Spec)[0]
	switch op {
	case engine.OpPublish:
		return engine.Command{Argv: []string{"sh", "-c", push(im.repo, im.tag, ref.Marker)}, Timeout: 2 * time.Minute}
	case engine.OpUnpublish:
		script := fmt.Sprintf(`skopeo delete --creds "conformance:$KURRA_OCI_TOKEN" docker://"$KURRA_OCI_HOST"/%s:%s`, im.repo, im.tag)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 2 * time.Minute}
	}
	return engine.Command{Argv: []string{"sh", "-c", pull("$KURRA_OCI_HOST", images(ref.Spec), true)}, Timeout: 5 * time.Minute}
}

// DirectCommand implements engine.Adapter: the same pull, from Docker Hub.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", pull("docker.io/library", images(ref.Spec), false)}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A pulled image is an OCI layout whose layer
// holds the marker; a layout without it is partial.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	dir := outDir + "/" + flat(images(ref.Spec)[0].repo)
	// A pull that failed leaves the layout's skeleton behind, which is no image;
	// a layer (a gzip file) that does not hold the marker is a partial one.
	script := fmt.Sprintf(`d=%[1]q
partial=
for b in "$d"/blobs/sha256/*; do
  [ -f "$b" ] || continue
  if tar -xzOf "$b" marker.txt 2>/dev/null | grep -qF %[2]q; then echo intact; exit 0; fi
  [ "$(head -c 2 "$b" | od -An -tx1 | tr -d ' ')" = 1f8b ] && partial=1
done
if [ -n "$partial" ]; then echo partial; else echo absent; fi`, dir, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter: an image has no manifest or lock
// file of its own.
func (Adapter) ProjectFiles() []string { return nil }

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"sh", "-c", "skopeo --version | awk '{print $3}'"}, Timeout: 60 * time.Second}
}
