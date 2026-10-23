package terraformhosted_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// adminPath is the admin route of a registry's removal, restore or purge of
// modules ("terraform-modules") or providers ("terraform-providers").
func (e *env) adminPath(registryID, kind, action string) string {
	return "/api/v1/tenants/" + e.tenant + "/registries/" + registryID + "/" + kind + "/" + action
}

type adminBody map[string]string

func (e *env) adminCallAt(path, token string, body adminBody) *httptest.ResponseRecorder {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.admin.ServeHTTP(rec, req)
	return rec
}

// moduleCall calls an admin route for modules of the main hosted registry.
func (e *env) moduleCall(action, token string, body adminBody) *httptest.ResponseRecorder {
	return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", action), token, body)
}

func (e *env) providerCall(action, token string, body adminBody) *httptest.ResponseRecorder {
	return e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-providers", action), token, body)
}

func vpcBody(version string) adminBody {
	b := adminBody{"namespace": nsAcme, "name": modVPC, "system": sysAWS}
	if version != "" {
		b["version"] = version
	}
	return b
}

func randomBody(version string) adminBody {
	b := adminBody{"namespace": nsAcme, "type": "random"}
	if version != "" {
		b["version"] = version
	}
	return b
}

func mustModule(t *testing.T, e *env, want int, action, token string, body adminBody) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.moduleCall(action, token, body)
	if rec.Code != want {
		t.Fatalf("modules %s %v: status = %d, want %d, body = %s", action, body, rec.Code, want, rec.Body.String())
	}
	return rec
}

func mustProvider(t *testing.T, e *env, want int, action, token string, body adminBody) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.providerCall(action, token, body)
	if rec.Code != want {
		t.Fatalf("providers %s %v: status = %d, want %d, body = %s", action, body, rec.Code, want, rec.Body.String())
	}
	return rec
}

type adminResult struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Versions []string `json:"versions"`
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) adminResult {
	t.Helper()
	var r adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

// requireModuleGone requires every route that serves the module version to
// answer 404: its download answer under any spelling, the archive location
// issued before the removal (GET and HEAD), and the version list.
func requireModuleGone(t *testing.T, e *env, version, staleLocation string) {
	t.Helper()
	for _, spelling := range []string{version, "v" + version, version + "+build"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := e.request(e.hosted, method, downloadPath(nsAcme, modVPC, sysAWS, spelling), tokenOwner); rec.Code != http.StatusNotFound {
				t.Fatalf("%s download of %s = %d, want 404", method, spelling, rec.Code)
			}
		}
	}
	if staleLocation != "" {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := e.request(e.hosted, method, staleLocation, ""); rec.Code != http.StatusNotFound {
				t.Fatalf("%s of the archive location issued before the removal = %d, want 404", method, rec.Code)
			}
		}
	}
	rec := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner)
	if rec.Code == http.StatusNotFound {
		return
	}
	requireStatus(t, rec, http.StatusOK)
	for _, v := range listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS) {
		if v == version {
			t.Fatalf("the version list still has %s", version)
		}
	}
}

// A removed module version is gone on every route at once, even through a
// download link issued before, can never be uploaded again in any spelling
// and never reaches a mirror. Other versions and the content stay.
func TestRemoval_ModuleVersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		for _, v := range []string{"1.0.0", "1.1.0"} {
			e.mustUploadModule(t, nsAcme, modVPC, sysAWS, v, moduleArchive(t, v))
		}
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")
		requireStatus(t, e.get(e.hosted, loc, ""), http.StatusOK)
		before := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner).Header().Get("ETag")
		objects := e.blobs.Len()

		res := decodeResult(t, mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("v1.0.0+x")))
		if res.Name != "acme/vpc/aws" || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("remove result = %+v", res)
		}
		requireModuleGone(t, e, "1.0.0", loc)
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); strings.Join(got, ",") != "1.1.0" {
			t.Fatalf("version list = %v, want only 1.1.0", got)
		}
		if after := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner).Header().Get("ETag"); after == before {
			t.Fatal("a removal left the version list ETag unchanged")
		}
		requireStatus(t, e.get(e.hosted, archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.1.0"), ""), http.StatusOK)

		// Never uploaded again, in any spelling; a refused upload writes nothing.
		for _, spelling := range []string{"1.0.0", "v1.0.0", "1.0.0+rebuild"} {
			rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, spelling, moduleArchive(t, "again-"+spelling))
			requireStatus(t, rec, http.StatusConflict)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("upload over a removed version (%s): %s", spelling, rec.Body.String())
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the mirror's upstream got %d requests, want 0", e.upstreamHits.Load())
		}
		if e.blobs.Len() != objects {
			t.Fatalf("objects = %d, want %d: removal keeps the content and a refused upload writes none", e.blobs.Len(), objects)
		}
		if kind, ok := e.tombstoneOf("acme/vpc/aws", "1.0.0"); !ok || kind != tombstones.KindRemoved {
			t.Fatalf("tombstone = %q, %v; want removed", kind, ok)
		}

		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, vpcBody("9.9.9"))
		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, adminBody{"namespace": nsAcme, "name": "nothing", "system": sysAWS, "version": "1.0.0"})
	})
}

// Removing a module with no version removes every published one; the address
// stays the registry's, the list is a 404 and a new version uploads.
func TestRemoval_ModuleWithoutVersionRemovesEveryVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			e.mustUploadModule(t, nsAcme, modVPC, sysAWS, v, moduleArchive(t, v))
		}
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		res := decodeResult(t, mustModule(t, e, http.StatusOK, "remove", tokenAdmin, adminBody{"namespace": "ACME", "name": "VPC", "system": "AWS", "reason": "retired"}))
		if res.State != "removed" || len(res.Versions) != 2 {
			t.Fatalf("remove result = %+v, want the two versions still published", res)
		}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			requireModuleGone(t, e, v, "")
			requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, v, moduleArchive(t, "again")), http.StatusConflict)
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, vpcBody(""))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.3.0", moduleArchive(t, "new"))
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); strings.Join(got, ",") != "1.3.0" {
			t.Fatalf("versions = %v, want only the new one", got)
		}
	})
}

// Restore needs registries:admin, works inside the retention window, clears
// the tombstone and brings the version back on every route; outside the
// window, after a purge, or for a version never removed it is a 409.
func TestRemoval_ModuleRestore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "restore")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)

		mustModule(t, e, http.StatusConflict, "restore", tokenAdmin, vpcBody("1.0.0")) // not removed
		mustModule(t, e, http.StatusForbidden, "remove", tokenOwner, vpcBody("1.0.0")) // terraform:publish does not remove
		mustModule(t, e, http.StatusOK, "remove", tokenDeleter, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusForbidden, "restore", tokenDeleter, vpcBody("1.0.0")) // terraform:delete is not registries:admin
		mustModule(t, e, http.StatusForbidden, "restore", tokenOwner, vpcBody("1.0.0"))   // publisher: no registries:admin
		mustModule(t, e, http.StatusForbidden, "restore", tokenReader, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusNotFound, "restore", tokenAdmin, vpcBody("9.9.9"))
		mustModule(t, e, http.StatusUnprocessableEntity, "restore", tokenAdmin, vpcBody(""))
		mustModule(t, e, http.StatusUnprocessableEntity, "restore", tokenAdmin, vpcBody("one"))
		requireModuleGone(t, e, "1.0.0", "")

		res := decodeResult(t, mustModule(t, e, http.StatusOK, "restore", tokenAdmin, vpcBody("v1.0.0+meta")))
		if res.State != "ready" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("restore result = %+v", res)
		}
		rec := e.get(e.hosted, archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0"), "")
		requireStatus(t, rec, http.StatusOK)
		if rec.Body.String() != string(archive) {
			t.Fatal("the restored archive differs")
		}
		if _, ok := e.tombstoneOf("acme/vpc/aws", "1.0.0"); ok {
			t.Fatal("the tombstone survived a restore")
		}
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive), http.StatusConflict)

		// Past the retention the removed version stays removed.
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		e.ageRemovals(31 * 24 * time.Hour)
		rec = mustModule(t, e, http.StatusConflict, "restore", tokenAdmin, vpcBody("1.0.0"))
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Fatalf("restore past retention: %s", rec.Body.String())
		}
		requireModuleGone(t, e, "1.0.0", "")
	})
}

// Purge needs registries:hard_delete and a removed version, deletes the
// archive from storage unless another version shares it, keeps a purged
// tombstone, ends the way back, and can be repeated.
func TestRemoval_ModulePurge(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		same := moduleArchive(t, "same")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", same)
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.1.0", same)
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.2.0", moduleArchive(t, "own"))
		objects := e.blobs.Len()
		if objects != 2 {
			t.Fatalf("objects = %d, want 2 (equal bytes share one)", objects)
		}

		mustModule(t, e, http.StatusConflict, "purge", tokenAdmin, vpcBody("1.0.0")) // still published
		mustModule(t, e, http.StatusConflict, "purge", tokenAdmin, vpcBody(""))
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody(v))
		}
		mustModule(t, e, http.StatusForbidden, "purge", tokenOwner, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusForbidden, "purge", tokenReader, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusNotFound, "purge", tokenAdmin, vpcBody("9.9.9"))

		// 1.1.0 still holds the shared archive.
		res := decodeResult(t, mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody("1.0.0")))
		if res.State != "purged" || len(res.Versions) != 1 {
			t.Fatalf("purge result = %+v", res)
		}
		if e.blobs.Len() != objects {
			t.Fatalf("objects = %d after purging a version whose archive is shared, want %d", e.blobs.Len(), objects)
		}
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody("1.1.0"))
		if e.blobs.Len() != objects-1 {
			t.Fatalf("objects = %d, want %d once the last holder is purged", e.blobs.Len(), objects-1)
		}
		// Repeatable, also for the whole module.
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody("1.1.0"))
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody(""))
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d after purging every version, want none", e.blobs.Len())
		}
		for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
			if kind, ok := e.tombstoneOf("acme/vpc/aws", v); !ok || kind != tombstones.KindPurged {
				t.Errorf("tombstone %s = %q, %v; want purged", v, kind, ok)
			}
			requireModuleGone(t, e, v, "")
			requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, v, moduleArchive(t, "again")), http.StatusConflict)
		}
		rec := mustModule(t, e, http.StatusConflict, "restore", tokenAdmin, vpcBody("1.0.0"))
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore of a purged version: %s", rec.Body.String())
		}
	})
}

// A lapsed license stops uploads and nothing else: an administrator can still
// remove, restore and purge, and everything published stays readable.
func TestRemoval_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "a"))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.1.0", moduleArchive(t, "b"))
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")

		e.ent.licensed.Store(false)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "2.0.0", moduleArchive(t, "c")), http.StatusForbidden)
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusOK)

		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusOK, "restore", tokenAdmin, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody("1.0.0"))
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("1.0.0"))
		mustProvider(t, e, http.StatusOK, "restore", tokenAdmin, randomBody("1.0.0"))
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("1.0.0"))
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody("1.0.0"))
	})
}

// An administrator of another tenant cannot touch this tenant's registries,
// a mirror has nothing to remove, and a removed registry takes no removal or
// restore but still takes a purge.
func TestRemoval_ScopeAndRegistryState(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "a"))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.1.0", moduleArchive(t, "b"))

		for _, action := range []string{"remove", "restore", "purge"} {
			mustModule(t, e, http.StatusForbidden, action, tokenOtherAdmin, vpcBody("1.0.0"))
			mustProvider(t, e, http.StatusForbidden, action, tokenOtherAdmin, randomBody("1.0.0"))
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusOK)

		// A mirror and an unknown or malformed registry.
		for _, action := range []string{"remove", "restore", "purge"} {
			rec := e.adminCallAt(e.adminPath(e.mirror.ID, "terraform-modules", action), tokenAdmin, vpcBody("1.0.0"))
			requireStatus(t, rec, http.StatusConflict)
			rec = e.adminCallAt(e.adminPath("00000000-0000-4000-8000-0000000000ff", "terraform-modules", action), tokenAdmin, vpcBody("1.0.0"))
			requireStatus(t, rec, http.StatusNotFound)
			rec = e.adminCallAt(e.adminPath("not-a-uuid", "terraform-modules", action), tokenAdmin, vpcBody("1.0.0"))
			requireStatus(t, rec, http.StatusNotFound)
		}
		// A registry of the same tenant holds its own copy.
		other := e.adminCallAt(e.adminPath(e.second.ID, "terraform-modules", "remove"), tokenAdmin, vpcBody("1.0.0"))
		requireStatus(t, other, http.StatusNotFound)

		// Validation.
		mustModule(t, e, http.StatusUnprocessableEntity, "remove", tokenAdmin, adminBody{"namespace": "a b", "name": modVPC, "system": sysAWS})
		mustModule(t, e, http.StatusUnprocessableEntity, "remove", tokenAdmin, adminBody{"namespace": nsAcme, "name": "", "system": sysAWS})
		mustModule(t, e, http.StatusUnprocessableEntity, "remove", tokenAdmin, vpcBody("not.a.version"))
		mustProvider(t, e, http.StatusUnprocessableEntity, "remove", tokenAdmin, adminBody{"namespace": nsAcme, "type": "../x"})
		rec := e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", "remove"), tokenAdmin, nil)
		requireStatus(t, rec, http.StatusUnprocessableEntity)

		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		objects := e.blobs.Len()
		e.removeRegistry()
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, vpcBody("1.1.0"))
		mustModule(t, e, http.StatusNotFound, "restore", tokenAdmin, vpcBody("1.0.0"))
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody("1.0.0"))
		if e.blobs.Len() != objects-1 {
			t.Fatalf("objects = %d, want %d: a purge works on a removed registry", e.blobs.Len(), objects-1)
		}
	})
}

// Every administrator change is audited through the governance seam.
func TestRemoval_Audited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cap := e.withGovernance()
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "a"))

		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		if !cap.has(audit.ActionHostedDelete, "via=admin", "scope=version", "state=removed", `versions="1.0.0"`) {
			t.Fatalf("no removal audit line:\n%s", cap.describe())
		}
		mustModule(t, e, http.StatusOK, "restore", tokenAdmin, vpcBody("1.0.0"))
		if !cap.has(audit.ActionHostedRestore, "via=admin") {
			t.Fatalf("no restore audit line:\n%s", cap.describe())
		}
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody(""))
		if !cap.has(audit.ActionHostedDelete, "scope=package") {
			t.Fatalf("no package removal audit line:\n%s", cap.describe())
		}
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody(""))
		if !cap.has(audit.ActionHostedPurge, "via=admin", "scope=package") {
			t.Fatalf("no purge audit line:\n%s", cap.describe())
		}
		// A refused call (wrong permission, unknown version) is not a change.
		cap.reset()
		mustModule(t, e, http.StatusNotFound, "remove", tokenAdmin, vpcBody("9.9.9"))
		mustModule(t, e, http.StatusForbidden, "purge", tokenOwner, vpcBody("1.0.0"))
		if cap.has(audit.ActionHostedDelete) || cap.has(audit.ActionHostedPurge) {
			t.Fatalf("a refused call was audited as a change:\n%s", cap.describe())
		}
	})
}

// A removal racing uploads of the same release ends removed: no upload gets
// past the tombstone, and the release stays gone.
func TestRemoval_ConcurrentRemovalAndUploads(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "first"))
		var wg sync.WaitGroup
		var created atomic.Int32
		for i := 0; i < 5; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "racer"))
				if rec.Code == http.StatusCreated {
					created.Add(1)
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := e.moduleCall("remove", tokenAdmin, vpcBody("1.0.0")); rec.Code != http.StatusOK {
				t.Errorf("remove: %s", describe(rec))
			}
		}()
		wg.Wait()
		if created.Load() != 0 {
			t.Fatalf("%d uploads of an existing release succeeded", created.Load())
		}
		requireModuleGone(t, e, "1.0.0", "")
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "late")), http.StatusConflict)
	})
}

// The ever-hosted release question for Terraform: a module and a provider
// count as purged when no version is left anywhere in the tenant.
func TestRemoval_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		check := func(ecosystem ecosystem.Ecosystem, name string) bool {
			t.Helper()
			purged, err := e.handler.AllVersionsPurged(ctx, e.tenant, ecosystem, name)
			if err != nil {
				t.Fatal(err)
			}
			return purged
		}
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "a"))
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")

		if check(registries.Terraform, "acme/vpc/aws") || check(registries.Terraform, "acme/random") {
			t.Fatal("published content reads as purged")
		}
		if check(registries.NPM, "acme/vpc/aws") {
			t.Fatal("another ecosystem's name reads as purged")
		}
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody(""))
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody(""))
		if check(registries.Terraform, "acme/vpc/aws") || check(registries.Terraform, "ACME/random") {
			t.Fatal("removed content reads as purged")
		}
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody(""))
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody(""))
		if !check(registries.Terraform, "acme/vpc/aws") || !check(registries.Terraform, "acme/random") {
			t.Fatal("purged content does not read as purged")
		}
		if !check(registries.Terraform, "acme/never/aws") {
			t.Fatal("a name with no content does not read as purged")
		}
	})
}

// blockingStore holds a write until released, to keep an upload's claim
// pending.
type blockingStore struct {
	storage.Store
	block   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (b *blockingStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if b.block.Load() {
		select {
		case b.entered <- struct{}{}:
		default:
		}
		<-b.release
	}
	return b.Store.Put(ctx, key, r)
}

// stalePending is the part of terraformpackage.Store and
// terraformpackage.ProviderStore a reaper source uses.
type stalePending interface {
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error)
	ReapPending(ctx context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)
}

// tenantOnly lists one tenant's stale claims of a store as a reaper source:
// the shared database may hold stale claims of other tenants that a test must
// not reap.
func tenantOnly(kind string, store stalePending, tenantID string) pendingreaper.Source {
	return pendingreaper.Source{Kind: kind, List: func(ctx context.Context, cutoff time.Time, _ int) ([]pendingreaper.Claim, error) {
		all, err := store.ListStalePending(ctx, cutoff, 100000)
		var mine []pendingreaper.Claim
		for _, c := range all {
			if c.TenantID != tenantID {
				continue
			}
			mine = append(mine, pendingreaper.Claim{
				ID: c.ID, TenantID: c.TenantID, RegistryID: c.RegistryID, Since: c.Since,
				Reap: func(ctx context.Context, cutoff time.Time, deleteKeys func(context.Context, []string) error) (bool, error) {
					return store.ReapPending(ctx, c, cutoff, deleteKeys)
				},
			})
		}
		return mine, err
	}}
}

// An upload that stalls leaves a pending claim. The reaper clears it once it
// is stale, the version uploads again, and the stalled upload, when it comes
// back, is told its claim is gone instead of publishing.
func TestRemoval_ReaperClearsAStalledUpload(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		store := &blockingStore{Store: e.blobs, entered: make(chan struct{}, 1), release: make(chan struct{})}
		e.gateway.Buckets = fixedBucket{store}
		store.block.Store(true)

		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			done <- e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "stalled"))
		}()
		select {
		case <-store.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the upload never reached storage")
		}
		// While it is in flight a second upload of the version is told to retry.
		store.block.Store(false)
		rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "second"))
		requireStatus(t, rec, http.StatusConflict)
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("an upload that found another in flight got no Retry-After")
		}

		job := &pendingreaper.Job{
			Spec: pendingreaper.Spec{Ecosystem: "terraform"},
			Sources: []pendingreaper.Source{
				tenantOnly("module", e.modules, e.tenant),
				tenantOnly("provider", e.providers, e.tenant),
			},
			Content: func(context.Context, string) (storage.Store, error) { return e.blobs, nil },
			Grace:   15 * time.Minute,
		}
		if res, err := job.Run(context.Background()); err != nil || res.Reaped != 0 {
			t.Fatalf("a fresh claim was reaped: %+v, %v", res, err)
		}
		e.backdatePending(time.Hour)
		if res, err := job.Run(context.Background()); err != nil || res.Reaped != 1 {
			t.Fatalf("reap = %+v, %v; want the stalled claim", res, err)
		}

		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "third"))
		close(store.release)
		stalled := <-done
		requireStatus(t, stalled, http.StatusConflict)
		if !strings.Contains(stalled.Body.String(), "abandoned") {
			t.Fatalf("the stalled upload ended with %s", stalled.Body.String())
		}
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); strings.Join(got, ",") != "1.0.0" {
			t.Fatalf("versions = %v, want the retried upload", got)
		}
	})
}

// requireProviderGone requires every route of a provider version to answer
// 404: the download metadata of each platform, the links issued before, and
// the version list.
func requireProviderGone(t *testing.T, e *env, version string, platforms [][2]string, stale []string) {
	t.Helper()
	for _, spelling := range []string{version, "v" + version, version + "+build"} {
		for _, p := range platforms {
			if rec := e.get(e.hosted, providerDownloadPath(nsAcme, "random", spelling, p[0], p[1]), tokenOwner); rec.Code != http.StatusNotFound {
				t.Fatalf("download of %s %s_%s = %d, want 404", spelling, p[0], p[1], rec.Code)
			}
		}
	}
	for _, u := range stale {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := e.request(e.hosted, method, u, ""); rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s issued before the removal = %d, want 404", method, u, rec.Code)
			}
		}
	}
	rec := e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner)
	if rec.Code == http.StatusNotFound {
		return
	}
	requireStatus(t, rec, http.StatusOK)
	var doc struct {
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for _, v := range doc.Versions {
		if v.Version == version {
			t.Fatalf("the provider version list still has %s", version)
		}
	}
}

// A provider version is removed whole, with every platform, and its zips,
// SHA256SUMS and signature answer 404 at once, including links issued before.
// Restore brings all of it back, purge deletes its objects, and the version
// is never uploaded again.
func TestRemoval_ProviderLifecycle(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		platforms := [][2]string{{"linux", "amd64"}, {"darwin", "arm64"}}
		r1 := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")
		r2 := newRelease(t, s, "random", "1.1.0", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, r1, "5.0")
		e.mustUploadProvider(t, nsAcme, r2, "5.0")
		objects := e.blobs.Len()

		doc := providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
		stale := []string{doc.DownloadURL, doc.ShasumsURL, doc.ShasumsSignatureURL}
		for _, u := range stale {
			requireStatus(t, e.get(e.hosted, u, ""), http.StatusOK)
		}

		mustProvider(t, e, http.StatusForbidden, "remove", tokenOwner, randomBody("1.0.0"))
		res := decodeResult(t, mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("v1.0.0+x")))
		if res.Name != "acme/random" || res.State != "removed" || len(res.Versions) != 1 || res.Versions[0] != "1.0.0" {
			t.Fatalf("remove result = %+v", res)
		}
		requireProviderGone(t, e, "1.0.0", platforms, stale)
		requireStatus(t, e.get(e.hosted, providerDownload(t, e, e.hosted, nsAcme, "random", "1.1.0", "linux", "amd64").DownloadURL, ""), http.StatusOK)
		if e.blobs.Len() != objects {
			t.Fatalf("objects = %d, want %d: removal keeps the content", e.blobs.Len(), objects)
		}
		if kind, ok := e.tombstoneOf("acme/random", "1.0.0"); !ok || kind != tombstones.KindRemoved {
			t.Fatalf("tombstone = %q, %v; want removed", kind, ok)
		}
		// The file names carry the version without a leading "v".
		for _, spelling := range [][2]string{{"1.0.0", "1.0.0"}, {"v1.0.0", "1.0.0"}, {"1.0.0+x", "1.0.0+x"}} {
			again := newRelease(t, s, "random", spelling[1], "linux_amd64")
			fields := [][2]string{{"namespace", nsAcme}, {"type", "random"}, {"version", spelling[0]}, {"protocols", "5.0"}}
			rec := e.post(t, tokenOwner, e.providerUploadPath(e.hosted.ID), fields, again.files())
			requireStatus(t, rec, http.StatusConflict)
			if !strings.Contains(rec.Body.String(), "removed") {
				t.Fatalf("upload over a removed version (%s): %s", spelling[0], rec.Body.String())
			}
		}
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("the mirror's upstream got %d requests, want 0", e.upstreamHits.Load())
		}

		// Restore: every platform and link works again.
		mustProvider(t, e, http.StatusForbidden, "restore", tokenOwner, randomBody("1.0.0"))
		mustProvider(t, e, http.StatusUnprocessableEntity, "restore", tokenAdmin, randomBody(""))
		mustProvider(t, e, http.StatusNotFound, "restore", tokenAdmin, randomBody("9.9.9"))
		res = decodeResult(t, mustProvider(t, e, http.StatusOK, "restore", tokenAdmin, randomBody("1.0.0")))
		if res.State != "ready" {
			t.Fatalf("restore result = %+v", res)
		}
		for _, p := range platforms {
			providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", p[0], p[1])
		}
		for _, u := range stale {
			requireStatus(t, e.get(e.hosted, u, ""), http.StatusOK)
		}
		mustProvider(t, e, http.StatusConflict, "restore", tokenAdmin, randomBody("1.0.0")) // not removed any more
		if _, ok := e.tombstoneOf("acme/random", "1.0.0"); ok {
			t.Fatal("the tombstone survived a restore")
		}

		// Past the retention it stays removed; purge is the end of it.
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("1.0.0"))
		e.ageRemovals(31 * 24 * time.Hour)
		mustProvider(t, e, http.StatusConflict, "restore", tokenAdmin, randomBody("1.0.0"))
		requireProviderGone(t, e, "1.0.0", platforms, stale)

		mustProvider(t, e, http.StatusConflict, "purge", tokenAdmin, randomBody("1.1.0")) // still published
		mustProvider(t, e, http.StatusForbidden, "purge", tokenOwner, randomBody("1.0.0"))
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody("1.0.0"))
		// 1.0.0 held the darwin zip, SHA256SUMS and signature of its own and the
		// linux zip: four objects, none shared with 1.1.0.
		if e.blobs.Len() != objects-4 {
			t.Fatalf("objects = %d, want %d after the purge", e.blobs.Len(), objects-4)
		}
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody("1.0.0")) // repeatable
		if kind, ok := e.tombstoneOf("acme/random", "1.0.0"); !ok || kind != tombstones.KindPurged {
			t.Fatalf("tombstone = %q, %v; want purged", kind, ok)
		}
		rec := mustProvider(t, e, http.StatusConflict, "restore", tokenAdmin, randomBody("1.0.0"))
		if !strings.Contains(rec.Body.String(), "purged") {
			t.Fatalf("restore of a purged version: %s", rec.Body.String())
		}
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0"), http.StatusConflict)

		// The whole provider.
		res = decodeResult(t, mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("")))
		if len(res.Versions) != 1 || res.Versions[0] != "1.1.0" {
			t.Fatalf("whole-provider removal = %+v, want the one published version", res)
		}
		requireStatus(t, e.get(e.hosted, providerVersionsPath(nsAcme, "random"), tokenOwner), http.StatusNotFound)
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody(""))
		if e.blobs.Len() != 0 {
			t.Fatalf("objects = %d after purging every version, want none", e.blobs.Len())
		}
	})
}

// A stalled provider upload is cleared by the reaper too, and the stalled
// upload ends without publishing.
func TestRemoval_ProviderStalledUploadIsReaped(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		store := &blockingStore{Store: e.blobs, entered: make(chan struct{}, 1), release: make(chan struct{})}
		e.gateway.Buckets = fixedBucket{store}
		store.block.Store(true)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64")

		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- e.uploadProvider(t, e.hosted.ID, nsAcme, r, "5.0") }()
		select {
		case <-store.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the upload never reached storage")
		}
		store.block.Store(false)
		e.backdatePending(time.Hour)
		job := &pendingreaper.Job{
			Spec: pendingreaper.Spec{Ecosystem: "terraform"},
			Sources: []pendingreaper.Source{
				tenantOnly("module", e.modules, e.tenant),
				tenantOnly("provider", e.providers, e.tenant),
			},
			Content: func(context.Context, string) (storage.Store, error) { return e.blobs, nil },
			Grace:   15 * time.Minute,
		}
		if res, err := job.Run(context.Background()); err != nil || res.Reaped != 1 {
			t.Fatalf("reap = %+v, %v; want the stalled claim", res, err)
		}
		e.mustUploadProvider(t, nsAcme, r, "5.0")
		close(store.release)
		stalled := <-done
		requireStatus(t, stalled, http.StatusConflict)
		if !strings.Contains(stalled.Body.String(), "abandoned") {
			t.Fatalf("the stalled upload ended with %s", stalled.Body.String())
		}
		providerDownload(t, e, e.hosted, nsAcme, "random", "1.0.0", "linux", "amd64")
	})
}
