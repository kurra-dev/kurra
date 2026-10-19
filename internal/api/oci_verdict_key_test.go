package api

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// The tag path carries the tag on the artifact for the verification decision
// but must store the verdict under the SAME key the digest-addressed GET reads
// it back from: version-less, and prefixed by the registry id for a mirror
// (not the tenant). Otherwise the verdict lands where nothing reads it.
// Regression guard for the 2026-10-19c security audit Finding 13.
func TestOCIVerdictStorageKey_VersionlessAndRegistryScoped(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	base := registry.Artifact{Ecosystem: "helm", Name: "charts/nginx", Path: "manifests/sha256:abc", UpstreamID: "up1", RegistryID: "reg1"}

	// The digest GET's key: the same artifact with no tag, scoped as the
	// gateway scopes a registry's artifact (registry id prefix).
	digestGetKey := base.RegistryID + "/" + base.CacheKey()

	// The tag path sets Version=tag; the verdict key must ignore it.
	tagged := base
	tagged.Version = "1.2.0"
	if got := ociVerdictStorageKey(principal, tagged); got != digestGetKey {
		t.Fatalf("tag-path verdict key = %q, want the version-less digest-GET key %q", got, digestGetKey)
	}

	// With no registry id, it falls back to the tenant prefix.
	noReg := base
	noReg.RegistryID = ""
	noReg.Version = "1.2.0"
	want := principal.TenantID + "/" + registry.Artifact{Ecosystem: "helm", Name: "charts/nginx", Path: "manifests/sha256:abc", UpstreamID: "up1"}.CacheKey()
	if got := ociVerdictStorageKey(principal, noReg); got != want {
		t.Fatalf("no-registry verdict key = %q, want %q", got, want)
	}
}
