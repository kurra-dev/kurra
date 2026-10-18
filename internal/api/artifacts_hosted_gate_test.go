package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// hostedDownloadEnv is a hosted npm registry with one catalogued, served file.
func hostedDownloadEnv(t *testing.T) (Deps, *fakeRegistryStore, registries.Registry, *cache.Gateway) {
	t.Helper()
	regs := newFakeRegistryStore()
	reg, err := regs.Create(context.Background(), registries.Registry{TenantID: "t1", Slug: "internal", Ecosystem: registries.NPM, Kind: registries.KindHosted})
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}
	key := reg.ID + "/npm/left-pad/left-pad-1.3.0.tgz"
	rec := catalog.Record{Ecosystem: "npm-published", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz", StorageKey: key, SizeBytes: 9}
	reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm-published/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
	store := storagetest.NewPresignStore()
	if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	gw := cache.New(registry.NewManager(), storagetest.Shared{Store: store})
	return Deps{Catalog: reader, Registries: regs, NpmHosted: &servedNpm{served: true}, Gateway: gw, PresignTTL: time.Minute}, regs, reg, gw
}

func hostedDownload(t *testing.T, deps Deps) (int, artifactDownloadResponse) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/download?ecosystem=npm&hosted=true&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, systemRolePrincipal(t, tenancy.RolePublisher))
	downloadArtifactHandler(deps)(c)
	var body artifactDownloadResponse
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

// A removed registry serves nothing on the wire, so its files get no console
// download either, though their rows and bytes stay until it is purged.
func TestDownloadArtifact_RemovedHostedRegistryGetsNoURL(t *testing.T) {
	deps, regs, reg, _ := hostedDownloadEnv(t)
	if code, body := hostedDownload(t, deps); code != http.StatusOK || body.Status != "ok" {
		t.Fatalf("before removal: %d %+v, want ok", code, body)
	}
	if _, err := regs.Remove(context.Background(), "t1", reg.ID); err != nil {
		t.Fatalf("remove registry: %v", err)
	}
	if code, body := hostedDownload(t, deps); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("a removed registry's file was handed a download URL: %+v", body)
	}

	// A Docker hosted row, whose catalog follows its tags, is refused too.
	dockerReg, err := regs.Create(context.Background(), registries.Registry{TenantID: "t1", Slug: "images", Ecosystem: registries.Docker, Kind: registries.KindHosted})
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}
	if _, err := regs.Remove(context.Background(), "t1", dockerReg.ID); err != nil {
		t.Fatalf("remove registry: %v", err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	if hostedFileServed(c, deps, "t1", catalog.Record{Ecosystem: "docker-published", Name: "app", StorageKey: dockerReg.ID + "/oci/manifests/abc"}) {
		t.Fatal("a removed Docker hosted registry's row passed")
	}
}
