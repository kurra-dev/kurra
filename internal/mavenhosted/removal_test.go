package mavenhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/pendingreaper"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// action posts an administrator's :promote, :restore or :purge of a version of
// com.acme:billing in the hosted registry.
func action(e *env, router http.Handler, token, version, verb string) *httptest.ResponseRecorder {
	return adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/"+version+":"+verb, token)
}

func removeVersion(e *env, router http.Handler, token, version string) *httptest.ResponseRecorder {
	return adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/"+version, token)
}

func decodeVersion(t *testing.T, rec *httptest.ResponseRecorder) mavenhosted.VersionResponse {
	t.Helper()
	var out mavenhosted.VersionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
	}
	return out
}

// requireGone fails unless every route of the version answers 404: the files,
// their checksums, a HEAD and a Range request.
func requireGone(t *testing.T, e *env, router http.Handler, version string) {
	t.Helper()
	for _, name := range []string{"billing-" + version + ".jar", "billing-" + version + ".pom"} {
		path := hostedURL + "/" + filePath(version, name)
		for _, suffix := range []string{"", ".sha1", ".md5", ".sha256", ".sha512"} {
			requireStatus(t, get(router, path+suffix), http.StatusNotFound)
		}
		requireStatus(t, request(router, http.MethodHead, path, tokenA, nil, nil), http.StatusNotFound)
		requireStatus(t, request(router, http.MethodGet, path, tokenA, nil, header("Range", "bytes=0-3")), http.StatusNotFound)
	}
	if doc, ok := tryMetadata(router, gaDir+"maven-metadata.xml"); ok {
		for _, v := range doc.Versioning.Versions {
			if v == version {
				t.Fatalf("metadata still lists the removed version %s", version)
			}
		}
	}
}

func objectExists(t *testing.T, e *env, body string) bool {
	t.Helper()
	_, _, s256, _ := sums([]byte(body))
	ok, err := e.blobs.Exists(context.Background(), mavenpackage.BlobKey(e.hosted, s256))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// A removed release is gone from every route at once and never reaches the
// public mirror, while the other versions keep being served.
func TestRemoval_VersionIsGoneEverywhere(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		deployRelease(t, router, "2.0.0")
		before := e.blobs.Len()

		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		requireGone(t, e, router, "1.0.0")
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("a removed version reached the mirror upstream %d times", e.upstreamHits.Load())
		}
		doc := readMetadata(t, router, gaDir+"maven-metadata.xml")
		if len(doc.Versioning.Versions) != 1 || doc.Versioning.Versions[0] != "2.0.0" || doc.Versioning.Latest != "2.0.0" || doc.Versioning.Release != "2.0.0" {
			t.Fatalf("metadata after the removal = %+v", doc.Versioning)
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar")), http.StatusOK)
		if e.blobs.Len() != before {
			t.Fatalf("objects = %d, want %d: removal keeps the content", e.blobs.Len(), before)
		}

		// With every release removed the artifact has no metadata.
		requireStatus(t, removeVersion(e, router, tokenAdmin, "2.0.0"), http.StatusNoContent)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml.sha1"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"2.0.0/"), http.StatusNotFound)
		if e.upstreamHits.Load() != 0 {
			t.Fatalf("a removed artifact reached the mirror upstream %d times", e.upstreamHits.Load())
		}
	})
}

// A removed release is never deployed again: any file, any principal, identical
// bytes or not, and a checksum sidecar.
func TestRemoval_RemovedReleaseRefusesEveryDeploy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		base := e.blobs.Len()

		jar := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"identical bytes":  put(router, jar, tokenA, []byte("jar-1.0.0")),
			"different bytes":  put(router, jar, tokenA, []byte("tampered")),
			"another pipeline": put(router, jar, tokenB, []byte("jar-1.0.0")),
			"a new file":       put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0-sources.jar"), tokenA, []byte("src")),
			"a checksum":       put(router, jar+".sha1", tokenA, []byte(strings.Repeat("a", 40))),
		} {
			if rec.Code != http.StatusConflict {
				t.Errorf("%s: status = %d, want 409 (%s)", name, rec.Code, rec.Body.String())
			}
		}
		requireGone(t, e, router, "1.0.0")
		if e.blobs.Len() != base {
			t.Fatalf("a refused deploy wrote an object: %d, want %d", e.blobs.Len(), base)
		}
		// The next version is free.
		deployRelease(t, router, "1.0.1")
	})
}

// Restore returns the release inside the retention window, clears its
// tombstone so it is served and listed again, and refuses what cannot be
// restored.
func TestRemoval_Restore(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")

		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusConflict) // not removed
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)

		requireStatus(t, action(e, router, tokenA, "1.0.0", "restore"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenReader, "1.0.0", "restore"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenOther, "1.0.0", "restore"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenAdmin, "9.9.9", "restore"), http.StatusNotFound)
		requireGone(t, e, router, "1.0.0")

		rec := action(e, router, tokenAdmin, "1.0.0", "restore")
		requireStatus(t, rec, http.StatusOK)
		if got := decodeVersion(t, rec); got.State != mavenpackage.StateReady || got.Version != "1.0.0" || got.GroupID != groupID || got.ArtifactID != artifact {
			t.Fatalf("restore response = %+v", got)
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		if doc := readMetadata(t, router, gaDir+"maven-metadata.xml"); len(doc.Versioning.Versions) != 1 || doc.Versioning.Versions[0] != "1.0.0" {
			t.Fatalf("metadata after the restore = %+v", doc.Versioning)
		}
		// Restored means published again: the same bytes are accepted as a
		// re-run, different bytes are not.
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar-1.0.0")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("tampered")), http.StatusConflict)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusConflict)

		// Past the retention period it is a 409 and the version stays removed.
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		e.ageRemovals(groupID, artifact, 31*24*time.Hour)
		rec = action(e, router, tokenAdmin, "1.0.0", "restore")
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "retention") {
			t.Errorf("body = %s", rec.Body.String())
		}
		requireGone(t, e, router, "1.0.0")
	})
}

// Purge deletes the content nothing else uses, keeps the version refused for
// good, can be repeated and cannot be undone.
func TestRemoval_PurgeDeletesContentAndKeepsTheTombstone(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		// 2.0.0's jar has the bytes of 1.0.0's jar.
		mustPut(t, router, filePath("2.0.0", "billing-2.0.0.jar"), []byte("jar-1.0.0"))
		mustPut(t, router, filePath("2.0.0", "billing-2.0.0.pom"), []byte("<project>2.0.0</project>"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("2.0.0"))

		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusConflict) // still published
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		requireStatus(t, action(e, router, tokenA, "1.0.0", "purge"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenReader, "1.0.0", "purge"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenOther, "1.0.0", "purge"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenAdmin, "9.9.9", "purge"), http.StatusNotFound)
		base := e.blobs.Len()

		rec := action(e, router, tokenAdmin, "1.0.0", "purge")
		requireStatus(t, rec, http.StatusOK)
		if got := decodeVersion(t, rec); got.State != mavenpackage.StatePurged {
			t.Fatalf("purge response = %+v", got)
		}
		if objectExists(t, e, "<project>1.0.0</project>") {
			t.Fatal("the purged version's own pom survived")
		}
		if !objectExists(t, e, "jar-1.0.0") {
			t.Fatal("the jar bytes 2.0.0 still uses were deleted")
		}
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects = %d, want %d", e.blobs.Len(), base-1)
		}
		// The shared bytes are still served under 2.0.0.
		if got := get(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar")).Body.String(); got != "jar-1.0.0" {
			t.Fatalf("2.0.0 jar = %q", got)
		}

		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusConflict)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar-1.0.0")), http.StatusConflict)
		requireGone(t, e, router, "1.0.0")
		// Repeating a purge succeeds and deletes nothing more.
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusOK)
		if e.blobs.Len() != base-1 {
			t.Fatalf("objects after a repeated purge = %d, want %d", e.blobs.Len(), base-1)
		}
		// Removing the other version and purging it deletes the shared bytes.
		requireStatus(t, removeVersion(e, router, tokenAdmin, "2.0.0"), http.StatusNoContent)
		requireStatus(t, action(e, router, tokenAdmin, "2.0.0", "purge"), http.StatusOK)
		if objectExists(t, e, "jar-1.0.0") || e.blobs.Len() != 0 {
			t.Fatalf("objects left after both purges: %d", e.blobs.Len())
		}
	})
}

// A snapshot is mutable content: removing it deletes it and its objects, with
// no tombstone, and it can be deployed again.
func TestRemoval_SnapshotIsAnOrdinaryDelete(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar"), []byte("snap"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0-SNAPSHOT"))
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar")), http.StatusOK)

		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0-SNAPSHOT"), http.StatusNoContent)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar")), http.StatusNotFound)
		if objectExists(t, e, "snap") {
			t.Fatal("the deleted snapshot's object survived")
		}
		// Nothing to restore or purge.
		requireStatus(t, action(e, router, tokenAdmin, "1.0-SNAPSHOT", "restore"), http.StatusNotFound)
		requireStatus(t, action(e, router, tokenAdmin, "1.0-SNAPSHOT", "purge"), http.StatusNotFound)
		mustPut(t, router, filePath("1.0-SNAPSHOT", "billing-1.0-SNAPSHOT.jar"), []byte("snap2"))
	})
}

// Removal, restore and purge are not license-gated, deploys are.
func TestRemoval_NotGatedByTheLicense(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		deployRelease(t, router, "2.0.0")
		e.ent.licensed.Store(false)

		requireStatus(t, put(router, hostedURL+"/"+filePath("3.0.0", "billing-3.0.0.jar"), tokenA, []byte("x")), http.StatusForbidden)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusOK)
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusOK)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusOK)
		requireGone(t, e, router, "1.0.0")
	})
}

// The removal routes are scoped to the tenant's own hosted registries; a purge
// also finds a registry that was removed, a removal does not.
func TestRemoval_RegistryAndTenantScope(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		deployRelease(t, router, "2.0.0")
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)

		base := "/api/v1/tenants/" + e.tenant + "/registries/"
		onRegistry := func(id, verb string) *httptest.ResponseRecorder {
			return adminRequest(router, http.MethodPost, base+id+"/maven-packages/com.acme/billing/1.0.0:"+verb, tokenAdmin)
		}
		for _, verb := range []string{"restore", "purge"} {
			requireStatus(t, onRegistry(e.mirror, verb), http.StatusConflict)
			requireStatus(t, onRegistry("00000000-0000-0000-0000-0000000000ff", verb), http.StatusNotFound)
			// The second hosted registry has no such version.
			requireStatus(t, onRegistry(e.second, verb), http.StatusNotFound)
		}
		other := adminRequest(router, http.MethodPost, "/api/v1/tenants/00000000-0000-0000-0000-0000000000a9/registries/"+e.hosted+"/maven-packages/com.acme/billing/1.0.0:purge", tokenAdmin)
		requireStatus(t, other, http.StatusForbidden)

		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/1.0.0:explode", tokenAdmin), http.StatusNotFound)

		e.removeRegistry()
		requireStatus(t, removeVersion(e, router, tokenAdmin, "2.0.0"), http.StatusNotFound)
		requireStatus(t, onRegistry(e.hosted, "restore"), http.StatusNotFound)
		requireStatus(t, onRegistry(e.hosted, "purge"), http.StatusOK)
	})
}

// Removal, restore and purge are audited with who did what; a refused call is
// audited as refused and changes nothing.
func TestRemoval_AuditsEveryChange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		gov := withGovernance(e)
		deployRelease(t, router, "1.0.0")
		mustPut(t, router, filePath("2.0.0-SNAPSHOT", "billing-2.0.0-SNAPSHOT.jar"), []byte("snap"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("2.0.0-SNAPSHOT"))
		gov.reset()

		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		ev := gov.only(t)
		if ev.Kind != hosted.EventDelete || ev.Name != "com.acme:billing" || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess ||
			!strings.Contains(ev.Detail, "via=admin") || !strings.Contains(ev.Detail, "state=removed") || !actorIs(ev, "admin") || ev.Registry.ID != e.hosted {
			t.Fatalf("remove event = %+v", ev)
		}
		gov.reset()
		requireStatus(t, removeVersion(e, router, tokenAdmin, "2.0.0-SNAPSHOT"), http.StatusNoContent)
		if ev := gov.only(t); ev.Kind != hosted.EventDelete || !strings.Contains(ev.Detail, "state=deleted") {
			t.Fatalf("snapshot removal event = %+v", ev)
		}

		gov.reset()
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusOK)
		if ev := gov.only(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedRestore || ev.Version != "1.0.0" || ev.Outcome != hosted.OutcomeSuccess || !actorIs(ev, "admin") {
			t.Fatalf("restore event = %+v", ev)
		}
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		gov.reset()
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusOK)
		if ev := gov.only(t); ev.Kind != hosted.EventChange || ev.Action != audit.ActionHostedPurge || ev.Version != "1.0.0" || !strings.Contains(ev.Detail, "via=admin") {
			t.Fatalf("purge event = %+v", ev)
		}

		gov.reset()
		requireStatus(t, action(e, router, tokenA, "1.0.0", "purge"), http.StatusForbidden)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusConflict)
		evs := gov.all()
		if len(evs) != 2 {
			t.Fatalf("refused calls reported %d events: %+v", len(evs), evs)
		}
		for _, ev := range evs {
			if ev.Kind != hosted.EventRefused || ev.Outcome == hosted.OutcomeSuccess {
				t.Fatalf("refused event = %+v", ev)
			}
		}
		if !strings.Contains(evs[0].Detail, "status=403") || !strings.Contains(evs[1].Detail, "status=409") {
			t.Fatalf("refused event details = %q, %q", evs[0].Detail, evs[1].Detail)
		}
	})
}

// Whatever the interleaving of a removal and deploys into the same release,
// the release ends removed, tombstoned and served on no route, and every deploy
// answers with a status a Maven client understands.
func TestRemoval_RacingDeploys(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")

		var wg sync.WaitGroup
		codes := make(chan int, 16)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				name := "billing-1.0.0-extra" + string(rune('a'+i)) + ".jar"
				codes <- put(router, hostedURL+"/"+filePath("1.0.0", name), tokenA, []byte("extra"+name)).Code
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- removeVersion(e, router, tokenAdmin, "1.0.0").Code
		}()
		wg.Wait()
		close(codes)
		for code := range codes {
			switch code {
			case http.StatusCreated, http.StatusNoContent, http.StatusConflict, http.StatusServiceUnavailable:
			default:
				t.Errorf("status %d during a removal racing deploys", code)
			}
		}
		requireGone(t, e, router, "1.0.0")
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar-1.0.0")), http.StatusConflict)
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "restore"), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
	})
}

// The ever-hosted release check asks whether every version of a name is
// purged.
func TestRemoval_AllVersionsPurged(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		ctx := context.Background()
		name := groupID + ":" + artifact
		purged := func() bool {
			ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, registries.Maven, name)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if !purged() {
			t.Fatal("a name with no versions is not purged")
		}
		deployRelease(t, router, "1.0.0")
		if purged() {
			t.Fatal("a published version counts as purged")
		}
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
		if purged() {
			t.Fatal("a removed version counts as purged")
		}
		requireStatus(t, action(e, router, tokenAdmin, "1.0.0", "purge"), http.StatusOK)
		if !purged() {
			t.Fatal("every version is purged")
		}
		if ok, _ := e.handler.AllVersionsPurged(ctx, e.tenant, registries.NPM, name); ok {
			t.Fatal("another ecosystem's name answered true")
		}
	})
}

// onlyTenant lists the test tenant's stale file claims as a reaper source: the
// shared database may hold stale claims of other tenants that a test must not
// reap.
func onlyTenant(store mavenpackage.Store, tenantID string) pendingreaper.Source {
	return pendingreaper.Source{List: func(ctx context.Context, cutoff time.Time, _ int) ([]pendingreaper.Claim, error) {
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

// A deploy that died after claiming a file blocks nothing for long: the reaper
// deletes the stale claim and the version it alone kept, a later deploy of the
// same file succeeds, and the reaper never touches a published release.
func TestRemoval_ReaperClearsAStalledDeploy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")

		key, snapshot, err := mavenpackage.ParseVersion("2.0.0")
		if err != nil {
			t.Fatal(err)
		}
		sum := strings.Repeat("c", 64)
		stalled, err := e.packages.ClaimFile(context.Background(), e.tenant, e.hosted, mavenpackage.ClaimRequest{
			GroupID: groupID, ArtifactID: artifact, Version: "2.0.0", VersionKey: key, Snapshot: snapshot, Principal: "token:crashed",
			File: mavenpackage.File{
				Path: filePath("2.0.0", "billing-2.0.0.jar"), Kind: mavenpackage.KindContent,
				ContentDigest: sum, SHA1: "s", MD5: "m", SHA512: "x", SizeBytes: 3,
			},
			LeaseTTL: time.Hour, ClaimGrace: time.Hour,
		})
		if err != nil {
			t.Fatal(err)
		}
		// Another pipeline is held off by the crashed deploy's lease.
		requireStatus(t, put(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar"), tokenB, []byte("jar-2.0.0")), http.StatusConflict)

		job := &pendingreaper.Job{
			Spec:    pendingreaper.Spec{Ecosystem: "maven"},
			Sources: []pendingreaper.Source{onlyTenant(e.packages, e.tenant)},
			Content: func(context.Context, string) (storage.Store, error) { return e.blobs, nil },
			Grace:   15 * time.Minute,
		}
		res, err := job.Run(context.Background())
		if err != nil || res.Reaped != 0 {
			t.Fatalf("run inside the grace period = %+v, %v", res, err)
		}
		e.ageClaims(time.Hour)
		res, err = job.Run(context.Background())
		if err != nil || res.Reaped != 1 {
			t.Fatalf("run past the grace period = %+v, %v", res, err)
		}
		if _, err := e.packages.CompleteFile(context.Background(), stalled, nil); err == nil {
			t.Fatal("the crashed deploy completed after its claim was reaped")
		}
		deployRelease(t, router, "2.0.0")
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar")), http.StatusOK)
	})
}

// A publisher's maven:publish no longer removes a version: removal needs
// registries:admin, the same as restore and promotion.
func TestRemoval_NeedsRegistriesAdmin(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		requireStatus(t, removeVersion(e, router, tokenA, "1.0.0"), http.StatusForbidden)
		requireStatus(t, removeVersion(e, router, tokenReader, "1.0.0"), http.StatusForbidden)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusOK)
		requireStatus(t, removeVersion(e, router, tokenAdmin, "1.0.0"), http.StatusNoContent)
	})
}
