package cache

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// The SBOM worker stores a document through PutDirect with an artifact scoped
// to its registry, as enterprise/internal/sbom/worker.go builds it. Registry
// and tenant purges delete the registry id's storage prefix; the document must
// be under it to go with the registry.
func TestSBOMDocumentKey_IsUnderRegistryPrefix_SecAudit(t *testing.T) {
	const registryID = "8b1c2d3e-0000-4000-8000-000000000001"
	store := memstore.New()
	gw := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	principal := auth.Principal{TenantID: "7a000000-0000-4000-8000-000000000002", OrganizationID: "org"}

	sbomArt := registry.Artifact{
		Ecosystem: "docker", Name: "team/app", UpstreamID: registryID, RegistryID: registryID,
		Path: "sbom/sha256:" + "ab" + ".cdx.json",
	}
	if _, err := gw.PutDirect(t.Context(), principal, sbomArt, strings.NewReader("{}")); err != nil {
		t.Fatalf("PutDirect: %v", err)
	}

	// What registries.Purger and tenantpurge.Purger delete.
	if _, err := store.DeletePrefix(t.Context(), registryID+"/"); err != nil {
		t.Fatalf("DeletePrefix: %v", err)
	}
	still, err := gw.ExistsDirect(t.Context(), principal, sbomArt)
	if err != nil {
		t.Fatalf("ExistsDirect: %v", err)
	}
	if still {
		t.Fatalf("the SBOM document survived a purge of its registry's storage prefix: key %q", storageKey(principal, sbomArt))
	}
}
