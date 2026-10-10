package cache

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Everything a registry caches lives under the registry's own prefix, so
// removing the registry's content removes it all, whatever the ecosystem.
func TestStorageKey_ARegistrysObjectsLiveUnderItsPrefix(t *testing.T) {
	principal := auth.Principal{TenantID: "tenant-1"}

	oci := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:abc", RegistryID: "reg-9", UpstreamID: "hub"}
	if key := storageKey(principal, oci); !strings.HasPrefix(key, "reg-9/") || strings.Contains(key, "tenant-1") {
		t.Fatalf("an OCI mirror's key = %q, want it under reg-9/ and not under the tenant", key)
	}

	explicit := registry.Artifact{Ecosystem: "npm", StorageKey: "reg-9/u1234/npm/x"}
	if key := storageKey(principal, explicit); key != "reg-9/u1234/npm/x" {
		t.Fatalf("an explicit key was changed: %q", key)
	}

	// An artifact that belongs to no registry keeps the tenant prefix.
	bare := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}
	if key := storageKey(principal, bare); !strings.HasPrefix(key, "tenant-1/") {
		t.Fatalf("a registry-less key = %q, want the tenant prefix", key)
	}
}
