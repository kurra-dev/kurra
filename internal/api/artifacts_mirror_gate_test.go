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
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// mirrorDownloadEnv is a mirror registry of the given ecosystem with one
// catalogued, cached file, wired for downloadArtifactHandler.
func mirrorDownloadEnv(t *testing.T, ecosystem, upstreamURL, name, version, path string) (Deps, registries.Registry, *cache.Gateway, catalog.Record) {
	t.Helper()
	regs := newFakeRegistryStore()
	reg, err := regs.Create(context.Background(), registries.Registry{TenantID: "t1", Slug: "m-" + ecosystem, Ecosystem: ecosystem, Kind: registries.KindMirror, UpstreamURL: upstreamURL})
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}
	key := reg.ID + "/" + ecosystem + "/" + path
	rec := catalog.Record{Ecosystem: ecosystem, Name: name, Version: version, Path: path, UpstreamID: reg.ID, RegistryID: reg.ID, StorageKey: key, SizeBytes: 3}
	reader := &fakeCatalogReader{records: map[string]catalog.Record{ecosystem + "/" + name + "/" + version + "/" + path: rec}}
	store := storagetest.NewPresignStore()
	if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("abc"))); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	mgr := registry.NewManager()
	gw := cache.New(mgr, storagetest.Shared{Store: store}, cache.WithUpstreamRateLimit(0, 0))
	deps := Deps{Registry: mgr, Catalog: reader, Registries: regs, Gateway: gw, PresignTTL: time.Minute}
	return deps, reg, gw, rec
}

func mirrorDownload(t *testing.T, deps Deps, ecosystem, name, version, path string) (int, artifactDownloadResponse) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	url := "/download?ecosystem=" + ecosystem + "&name=" + name + "&version=" + version + "&path=" + path
	c.Request = httptest.NewRequest(http.MethodGet, url, nil)
	c.Request.RemoteAddr = "203.0.113.7:4444"
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, systemRolePrincipal(t, tenancy.RoleAdmin))
	downloadArtifactHandler(deps)(c)
	var body artifactDownloadResponse
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

// The console mirror download applies the per-mirror upstream-access IP
// allowlist the wire read applies: a caller the allowlist excludes gets no URL.
// Regression guard for the 2026-10-19c security audit Finding 8.
func TestMirrorDownload_UpstreamAccessAllowlistIsApplied(t *testing.T) {
	deps, _, _, _ := mirrorDownloadEnv(t, registries.NPM, "", "left-pad", "1.3.0", "left-pad-1.3.0.tgz")
	deps.UpstreamAccess = &fakeUpstreamAccessChecker{allow: false}
	if code, body := mirrorDownload(t, deps, registries.NPM, "left-pad", "1.3.0", "left-pad-1.3.0.tgz"); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("a mirror download from a disallowed client IP was handed a URL: %+v", body)
	}
}

// The console mirror download applies the reservation deny the wire applies,
// using the same per-ecosystem name derivation — not just the package name. A
// maven path whose group:artifact (a secondary name) is reserved is refused.
// Regression guard for the 2026-10-19c security audit Finding 8.
func TestMirrorDownload_ReservationDenyUsesSecondaryNames(t *testing.T) {
	deps, _, _, _ := mirrorDownloadEnv(t, registries.Maven, "https://repo1.example", "com.acme:lib", "1.0", "com/acme/lib/1.0/lib-1.0.jar")
	denier := &fakeMirrorDenier{}
	denier.setDenied("com.acme:lib") // the group:artifact, which rec.Name alone would miss
	deps.MirrorDenier = denier

	if code, body := mirrorDownload(t, deps, registries.Maven, "com.acme:lib", "1.0", "com/acme/lib/1.0/lib-1.0.jar"); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("a mirror download of a reserved group:artifact was handed a URL: %+v", body)
	}
	var sawSecondary bool
	for _, call := range denier.calls {
		if call.name == "com.acme:lib" {
			sawSecondary = true
		}
	}
	if !sawSecondary {
		t.Fatalf("the console did not check the group:artifact name; it checked %+v", denier.calls)
	}
}

// The console mirror download runs the same signature policy the wire runs. For
// an rpm mirror row (adapter nil before the fix, so checkSignature was a no-op)
// with an unsigned record under signatures:require, the download is refused.
// Regression guard for the 2026-10-19c security audit Finding 7.
func TestMirrorDownload_RPMSignaturePolicyIsEnforced(t *testing.T) {
	deps, _, gw, rec := mirrorDownloadEnv(t, registries.RPM, "https://rpm.example/repo", "nginx", "1.0.0", "Packages/nginx-1.0.0.x86_64.rpm")
	gw.Signatures = signature.New(nil)
	gw.Signature = sigPolicy{}
	gw.Settings = sigSettings{tenancy.SignaturePolicyKey: "require"}
	if err := gw.Signatures.Save(context.Background(), "t1", rec.StorageKey, signature.Record{State: signature.StateUnsigned, Reason: "no signature"}); err != nil {
		t.Fatal(err)
	}

	if code, body := mirrorDownload(t, deps, registries.RPM, "nginx", "1.0.0", "Packages/nginx-1.0.0.x86_64.rpm"); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("an unsigned rpm mirror file under signatures:require was handed a URL: %+v", body)
	}
}

// The sharp apt case: a cached .deb with NO stored signature record. Before the
// fix the console's adapter had no Metadata source, so apt's VerifyContent
// returned NotApplicable (which passes) and the file was served under
// signatures:require. The console now binds apt verification, so a .deb whose
// signed repository metadata has not been fetched is Unverifiable and refused.
// A no-stored-record case is essential: a stored unsigned record would be
// refused via the record lookup even without the bind (false confidence).
// Regression guard for the 2026-10-19c security audit Finding 7.
func TestMirrorDownload_AptSignaturePolicyIsEnforcedWithoutAStoredRecord(t *testing.T) {
	aptSuiteSightings = &aptSightings{seen: map[string]map[string]time.Time{}}
	deps, _, gw, _ := mirrorDownloadEnv(t, registries.Apt, "https://deb.example/repo", "bash", "1.0", "pool/main/b/bash/bash_1.0_amd64.deb")
	deps.SigningKeys = staticKeyStore{}
	gw.Signatures = signature.New(nil)
	gw.Signature = sigPolicy{}
	gw.Settings = sigSettings{tenancy.SignaturePolicyKey: "require"}
	// No stored record, and no Release fetched for the mirror.

	if code, body := mirrorDownload(t, deps, registries.Apt, "bash", "1.0", "pool/main/b/bash/bash_1.0_amd64.deb"); code == http.StatusOK && body.Status == "ok" {
		t.Fatalf("an unverifiable apt mirror .deb under signatures:require was handed a URL: %+v", body)
	}
}
