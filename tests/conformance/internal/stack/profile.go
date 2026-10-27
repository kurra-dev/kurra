package stack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Profile is a kurra build and process configuration. A stack is started for
// one profile and reused by every scenario that asks for it; scenarios that
// need different process-level settings (an environment variable, the
// enterprise build) name a different profile.
type Profile struct {
	Name string
	// Enterprise selects the enterprise build under a development licence
	// that enables every feature the scenarios exercise.
	Enterprise bool
	// PublicUpstream points the scenario's mirror at the public registry's
	// own hostname, which on the upstream network is the fixture. kurra then
	// treats its upstream as the real public registry and runs the checks it
	// reserves for one (an advisory check before the first download). The
	// canary does not claim that hostname in such a stack: kurra shares the
	// client network with it and would otherwise resolve to the canary.
	PublicUpstream bool
	// PublicHost is the hostname of that public registry; empty is npm's.
	PublicHost string
	// Fixture is the upstream protocol the fixture speaks (the fixture
	// binary's -mode); empty is npm. The runner sets it from the adapter.
	Fixture string
	// HostRegistries makes kurra serve registries addressed by hostname
	// (<slug>.RegistryBaseDomain), which Terraform and OCI clients need. The
	// runner sets it for an adapter whose registries are.
	HostRegistries bool
	// Env overrides or adds kurra environment variables.
	Env map[string]string
}

// PublicHostName is the hostname the stack answers for as the public registry
// when PublicUpstream is set.
func (p Profile) PublicHostName() string {
	if p.PublicHost != "" {
		return p.PublicHost
	}
	return PublicNPMHost
}

// Profiles are the named profiles scenarios may use. Every one runs the
// enterprise build under the development licence: an open-source deployment
// holds at most ten mirrors and each scenario creates its own.
var Profiles = []Profile{
	{Name: "default", Enterprise: true},
	{Name: "enterprise-public", Enterprise: true, PublicUpstream: true},
	// Short presigned-URL lifetime, to watch an expired redirect fail.
	{Name: "short-presign", Enterprise: true, Env: map[string]string{"KURRA_PRESIGN_TTL": "4s"}},
}

// ProfileByName returns the named profile; "" is the default. "enterprise"
// is the default's former name.
func ProfileByName(name string) (Profile, bool) {
	if name == "" || name == "enterprise" {
		name = "default"
	}
	for _, p := range Profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}

// licenseFeatures are the features the enterprise profile's development
// licence grants.
const licenseFeatures = "sso,advanced_rbac,artifact_governance,sbom,custom_roles,typosquat_detection," +
	"distributed_runtime,advisory_block," +
	"audit_export,workload_identity,minimum_age,registry_signatures,license_compliance," +
	"slsa_provenance"

const (
	enterpriseImage = "kurra-conformance-ee:dev"
	devKeyDir       = "deploy/dev-license"
)

// Available reports whether p can be built here, and why not if it cannot.
// The enterprise build needs the enterprise submodule and the development
// licence keys (`make license-generate`).
func Available(ctx context.Context, p Profile) (bool, string) {
	if !p.Enterprise {
		return true, ""
	}
	root, err := repoRoot(ctx)
	if err != nil {
		return false, err.Error()
	}
	if _, err := os.Stat(filepath.Join(root, "enterprise", "cmd", "licensemint")); err != nil {
		return false, "the enterprise/ submodule is not checked out"
	}
	for _, f := range []string{"private.key", "public.key"} {
		if _, err := os.Stat(filepath.Join(root, devKeyDir, f)); err != nil {
			return false, "no development licence keys in " + devKeyDir + " (run make license-generate)"
		}
	}
	return true, ""
}

func readKey(root, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, devKeyDir, name))
	return strings.TrimSpace(string(b)), err
}

var (
	licenseOnce sync.Once
	licenseData []byte
	licenseErr  error
)

// mintLicense mints (once per process) a development licence for the
// enterprise profile.
func mintLicense(ctx context.Context, root string) ([]byte, error) {
	licenseOnce.Do(func() {
		priv, err := readKey(root, "private.key")
		if err != nil {
			licenseErr = err
			return
		}
		out, err := os.CreateTemp("", "conformance-license-*")
		if err != nil {
			licenseErr = err
			return
		}
		name := out.Name()
		_ = out.Close()
		defer func() { _ = os.Remove(name) }()
		cmd := exec.CommandContext(ctx, "go", "run", "-tags", "enterprise", "./enterprise/cmd/licensemint",
			"-private-key", priv, "-key-id", "dev", "-org", "*", "-features", licenseFeatures,
			"-max-tenants", "1000", "-max-mirrors", "1000", "-max-hosted-registries", "1000", "-expires-in", "24h", "-out", name)
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			licenseErr = fmt.Errorf("mint licence: %w: %s", err, strings.TrimSpace(string(b)))
			return
		}
		licenseData, licenseErr = os.ReadFile(name)
	})
	return licenseData, licenseErr
}

// kurraImage ensures the image for p and returns its name.
func kurraImage(ctx context.Context, p Profile, override string) (string, error) {
	if override != "" {
		return override, nil
	}
	root, err := repoRoot(ctx)
	if err != nil {
		return "", err
	}
	dockerfile := filepath.Join(root, "deploy", "Dockerfile")
	rev := func(ctx context.Context) (string, error) { return repoRev(ctx, root, kurraSources...) }
	if !p.Enterprise {
		return defaultKurraImage, ensureImage(ctx, defaultKurraImage, root, dockerfile, rev)
	}
	pub, err := readKey(root, "public.key")
	if err != nil {
		return "", err
	}
	eeRev := func(ctx context.Context) (string, error) {
		r, err := rev(ctx)
		return r + "-ee-" + pub[:min(8, len(pub))], err
	}
	err = ensureImage(ctx, enterpriseImage, root, dockerfile, eeRev,
		"--build-arg", "GO_BUILD_TAGS=enterprise devlicense",
		"--build-arg", "MAIN_PKG=./enterprise/cmd/kurra",
		"--build-arg", "GO_LDFLAGS=-X github.com/kurra-dev/kurra/enterprise/internal/license.devPublicKeyBase64="+pub)
	return enterpriseImage, err
}
