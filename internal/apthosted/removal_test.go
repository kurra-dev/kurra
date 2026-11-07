package apthosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

const helloPool = "/apt/corp/pool/h/hello/hello_1.0_amd64.deb"

// adminPost sends a JSON admin call to the registry's package routes.
func (e *env) adminPost(reg registries.Registry, action, token string, body any) *httptest.ResponseRecorder {
	var raw []byte
	switch b := body.(type) {
	case string:
		raw = []byte(b)
	default:
		raw, _ = json.Marshal(b)
	}
	req := httptest.NewRequest(http.MethodPost, e.adminPath(reg, "/apt-packages/"+action), bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(e.router, req)
}

func ref(name, version, arch string) map[string]string {
	return map[string]string{"name": name, "version": version, "arch": arch}
}

func (e *env) remove(t *testing.T, reg registries.Registry, r map[string]string) {
	t.Helper()
	requireStatus(t, e.adminPost(reg, "remove", tokenAdmin, r), http.StatusOK)
}

func releaseDate(t *testing.T, release []byte) time.Time {
	t.Helper()
	d, err := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", field(string(release), "Date"))
	if err != nil {
		t.Fatalf("Date %q: %v", field(string(release), "Date"), err)
	}
	return d
}

func TestRemoval_TheFileIs404AtOnceAndTheNextIndexLeavesThePackageOut(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", deb{name: "keep", version: "1.0", arch: "amd64"})
	requireStatus(t, e.getMember(helloPool), http.StatusOK)
	before := releaseDate(t, e.readFile(t, "/apt/corp/dists/stable/Release"))

	rec := e.adminPost(e.hosted, "remove", tokenAdmin, map[string]string{"name": "hello", "version": "1.0", "arch": "amd64", "reason": "bad build"})
	requireStatus(t, rec, http.StatusOK)
	body := decode(t, rec)
	if body["name"] != "hello" || body["state"] != "removed" || body["filename"] != "hello_1.0_amd64.deb" {
		t.Errorf("body = %v", body)
	}
	if _, ok := body["warnings"]; ok {
		t.Errorf("a registry without tenant signing has nothing to warn about: %v", body["warnings"])
	}

	requireStatus(t, e.getMember(helloPool), http.StatusNotFound)
	requireStatus(t, e.requestWith(http.MethodHead, helloPool, tokenMember, nil), http.StatusNotFound)
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if strings.Contains(packages, "Package: hello") || !strings.Contains(packages, "Package: keep") {
		t.Errorf("Packages after the removal:\n%s", packages)
	}
	requireStatus(t, e.getMember("/apt/corp/pool/k/keep/keep_1.0_amd64.deb"), http.StatusOK)
	// apt keeps its lists when the Release is not newer, so the removal's
	// snapshot must be.
	if after := releaseDate(t, e.readFile(t, "/apt/corp/dists/stable/Release")); !after.After(before) {
		t.Errorf("Release Date after the removal %v is not later than %v", after, before)
	}

	// The name, version and architecture are not uploaded again.
	again := e.upload(t, e.hosted, uploadForm{data: hello("1.0").bytes(), suite: "stable"})
	requireStatus(t, again, http.StatusConflict)
	if !strings.Contains(again.Body.String(), "removed") {
		t.Errorf("the refusal does not say why: %s", again.Body.String())
	}
	// Removing it twice finds nothing.
	requireStatus(t, e.adminPost(e.hosted, "remove", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusNotFound)

	var removed []string
	for _, ev := range e.audits.take() {
		if ev.Action == audit.ActionHostedDelete {
			removed = append(removed, ev.Detail)
		}
	}
	if len(removed) != 1 || !strings.Contains(removed[0], "via=admin") || !strings.Contains(removed[0], `version="1.0/amd64"`) {
		t.Errorf("delete audit events = %v", removed)
	}
}

func TestRemoval_ASupersededVersionIsRemovedLikeAnyOther(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "keep", version: "5.0", arch: "amd64"})
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", hello("2.0"))
	// Superseding did not remove the old version: its file is served.
	requireStatus(t, e.getMember(helloPool), http.StatusOK)

	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	requireStatus(t, e.getMember(helloPool), http.StatusNotFound)
	requireStatus(t, e.getMember("/apt/corp/pool/h/hello/hello_2.0_amd64.deb"), http.StatusOK)
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if !strings.Contains(packages, "Version: 2.0") || strings.Contains(packages, "Version: 1.0") {
		t.Errorf("Packages:\n%s", packages)
	}

	// Removing the newest version does not list the older one again.
	e.publish(t, e.hosted, "stable", hello("3.0"))
	e.remove(t, e.hosted, ref("hello", "3.0", "amd64"))
	packages = string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if strings.Contains(packages, "Package: hello") {
		t.Errorf("Packages after the newest version was removed:\n%s", packages)
	}
	requireStatus(t, e.getMember("/apt/corp/pool/h/hello/hello_2.0_amd64.deb"), http.StatusOK)
}

func TestRemoval_ARemovedVersionDoesNotBlockALowerOneAndSuite(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("2.0"))
	e.remove(t, e.hosted, ref("hello", "2.0", "amd64"))
	// The removed 2.0 is not listed, so a 1.5 can be published.
	e.publish(t, e.hosted, "stable", hello("1.5"))
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if !strings.Contains(packages, "Version: 1.5") {
		t.Errorf("Packages:\n%s", packages)
	}
}

func TestRestore_ListsThePackageAgainWithALaterDate(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", deb{name: "keep", version: "1.0", arch: "amd64"})
	published := releaseDate(t, e.readFile(t, "/apt/corp/dists/stable/Release"))
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	removed := releaseDate(t, e.readFile(t, "/apt/corp/dists/stable/Release"))

	requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.1", "amd64")), http.StatusNotFound)
	rec := e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.0", "amd64"))
	requireStatus(t, rec, http.StatusOK)
	if body := decode(t, rec); body["state"] != "ready" {
		t.Errorf("body = %v", body)
	}
	requireStatus(t, e.getMember(helloPool), http.StatusOK)
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if !strings.Contains(packages, "Package: hello") {
		t.Errorf("Packages after the restore:\n%s", packages)
	}
	// Each snapshot is later than the last, or apt keeps its older lists.
	restored := releaseDate(t, e.readFile(t, "/apt/corp/dists/stable/Release"))
	if !removed.After(published) || !restored.After(removed) {
		t.Errorf("Dates: published %v, removed %v, restored %v are not strictly increasing", published, removed, restored)
	}
	// The tombstone is gone, so the restored package is a live one: a second
	// restore says so, and it can be removed again.
	requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusConflict)
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))

	var restoredEvents int
	for _, ev := range e.audits.take() {
		if ev.Action == audit.ActionHostedRestore {
			restoredEvents++
		}
	}
	if restoredEvents != 1 {
		t.Errorf("restore audit events = %d, want 1", restoredEvents)
	}
}

func TestRestore_AfterTheRetentionIsAConflict(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	if _, err := e.database.NewRaw("UPDATE apt_packages SET removed_at = now() - interval '40 days' WHERE registry_id = ?", e.hosted.ID).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.0", "amd64"))
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "retention") {
		t.Errorf("body = %s", rec.Body.String())
	}
	requireStatus(t, e.getMember(helloPool), http.StatusNotFound)
}

func TestPurge_DeletesTheFileAndNothingBringsThePackageBack(t *testing.T) {
	e := newEnv(t)
	d := hello("1.0")
	data := d.bytes()
	e.publish(t, e.hosted, "stable", d)
	key := aptpackage.PoolKey(e.hosted.ID, sha256Hex(data))
	r := ref("hello", "1.0", "amd64")

	// A published package is not purged.
	requireStatus(t, e.adminPost(e.hosted, "purge", tokenAdmin, r), http.StatusConflict)
	e.remove(t, e.hosted, r)
	if ok, _ := e.blobs.Exists(t.Context(), key); !ok {
		t.Fatal("a removal deleted the file; it is kept until the purge")
	}
	rec := e.adminPost(e.hosted, "purge", tokenAdmin, r)
	requireStatus(t, rec, http.StatusOK)
	if body := decode(t, rec); body["state"] != "purged" {
		t.Errorf("body = %v", body)
	}
	if ok, _ := e.blobs.Exists(t.Context(), key); ok {
		t.Error("the purge left the file in storage")
	}
	requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, r), http.StatusConflict)
	requireStatus(t, e.upload(t, e.hosted, uploadForm{data: data, suite: "stable"}), http.StatusConflict)
	requireStatus(t, e.getMember(helloPool), http.StatusNotFound)

	// A repeated purge repeats the delete, which retries one that failed.
	if _, err := e.blobs.Put(t.Context(), key, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, e.adminPost(e.hosted, "purge", tokenAdmin, r), http.StatusOK)
	if ok, _ := e.blobs.Exists(t.Context(), key); ok {
		t.Error("the repeated purge did not delete the file")
	}

	var purged int
	for _, ev := range e.audits.take() {
		if ev.Action == audit.ActionHostedPurge {
			purged++
		}
	}
	if purged != 2 {
		t.Errorf("purge audit events = %d, want 2", purged)
	}
}

func TestPurge_IsAllowedOnARemovedRegistry(t *testing.T) {
	e := newEnv(t)
	d := hello("1.0")
	e.publish(t, e.hosted, "stable", d)
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	if _, err := e.regs.Remove(t.Context(), e.tenant, e.hosted.ID); err != nil {
		t.Fatal(err)
	}
	// Removal and restore need a live registry; the purge does not.
	requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusNotFound)
	requireStatus(t, e.adminPost(e.hosted, "purge", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusOK)
}

func TestRemoval_RemoveRestorePurgeKeepsNewerReadable(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", hello("2.0"))

	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusOK)
	e.remove(t, e.hosted, ref("hello", "1.0", "amd64"))
	requireStatus(t, e.adminPost(e.hosted, "purge", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusOK)
	requireStatus(t, e.getMember("/apt/corp/pool/h/hello/hello_2.0_amd64.deb"), http.StatusOK)
}

func TestRemoval_Authorization(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	r := ref("hello", "1.0", "amd64")

	for _, action := range []string{"remove", "restore", "purge"} {
		t.Run(action, func(t *testing.T) {
			// The publisher may upload but does not administer the registry.
			requireStatus(t, e.adminPost(e.hosted, action, tokenMember, r), http.StatusForbidden)
			requireStatus(t, e.adminPost(e.hosted, action, tokenReader, r), http.StatusForbidden)
			rec := e.adminPost(e.hosted, action, tokenOther, r)
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
				t.Errorf("another tenant: status = %d, want 403 or 404", rec.Code)
			}
			req := httptest.NewRequest(http.MethodPost, e.adminPath(e.hosted, "/apt-packages/"+action), strings.NewReader("{}"))
			requireStatus(t, serve(e.router, req), http.StatusUnauthorized)
		})
	}
	requireStatus(t, e.getMember(helloPool), http.StatusOK)

	t.Run(string(rbac.PermissionAptDelete)+" removes but does not restore", func(t *testing.T) {
		requireStatus(t, e.adminPost(e.hosted, "remove", tokenDeleter, r), http.StatusOK)
		requireStatus(t, e.adminPost(e.hosted, "restore", tokenDeleter, r), http.StatusForbidden)
		requireStatus(t, e.adminPost(e.hosted, "restore", tokenAdmin, r), http.StatusOK)
	})

	t.Run("another tenant's registry of the same slug is untouched", func(t *testing.T) {
		d := hello("1.0")
		upload := uploadRequest(t, tokenOther, "/api/v1/tenants/"+e.otherTenant+"/registries/"+e.otherHosted.ID+"/apt-packages", uploadForm{data: d.bytes(), suite: "stable"})
		requireStatus(t, serve(e.router, upload), http.StatusCreated)
		e.remove(t, e.hosted, r)
		packages := e.get("/apt/corp/dists/stable/main/binary-amd64/Packages", tokenOther)
		requireStatus(t, packages, http.StatusOK)
		if !strings.Contains(packages.Body.String(), "Package: hello") {
			t.Errorf("the other tenant's index lost the package:\n%s", packages.Body.String())
		}
		requireStatus(t, e.get(helloPool, tokenOther), http.StatusOK)
		requireStatus(t, e.adminPost(e.hosted, "remove", tokenAdmin, r), http.StatusNotFound)
	})
}

func TestRemoval_Validation(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	tests := []struct {
		name   string
		body   any
		status int
	}{
		{"not JSON", "{", http.StatusBadRequest},
		{"no name", map[string]string{"version": "1.0", "arch": "amd64"}, http.StatusUnprocessableEntity},
		{"a name with capitals", ref("Hello", "1.0", "amd64"), http.StatusUnprocessableEntity},
		{"no version", map[string]string{"name": "hello", "arch": "amd64"}, http.StatusUnprocessableEntity},
		{"a bad version", ref("hello", "not a version", "amd64"), http.StatusUnprocessableEntity},
		{"a bad architecture", ref("hello", "1.0", "AMD 64"), http.StatusUnprocessableEntity},
		{"no architecture", map[string]string{"name": "hello", "version": "1.0"}, http.StatusUnprocessableEntity},
		{"an unknown package", ref("nothing", "1.0", "amd64"), http.StatusNotFound},
		{"another architecture", ref("hello", "1.0", "arm64"), http.StatusNotFound},
	}
	for _, action := range []string{"remove", "restore", "purge"} {
		for _, tt := range tests {
			t.Run(action+" "+tt.name, func(t *testing.T) {
				requireStatus(t, e.adminPost(e.hosted, action, tokenAdmin, tt.body), tt.status)
			})
		}
	}
	t.Run("a mirror has no packages", func(t *testing.T) {
		requireStatus(t, e.adminPost(e.mirror, "remove", tokenAdmin, ref("hello", "1.0", "amd64")), http.StatusConflict)
	})
	t.Run("an unknown registry", func(t *testing.T) {
		path := "/api/v1/tenants/" + e.tenant + "/registries/00000000-0000-0000-0000-000000000000/apt-packages/remove"
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"name":"hello","version":"1.0","arch":"amd64"}`))
		req.Header.Set("Authorization", "Bearer "+tokenAdmin)
		req.Header.Set("Content-Type", "application/json")
		requireStatus(t, serve(e.router, req), http.StatusNotFound)
	})
	requireStatus(t, e.getMember(helloPool), http.StatusOK)
}

// With tenant signing the removal cannot change the signed Release: it keeps
// listing the package, whose file is already gone, until the tenant signs the
// new snapshot, and the response says so.
func TestRemoval_WithTenantSigningTheSignedReleaseListsThePackageUntilItIsResigned(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	e.publish(t, e.signed, "stable", deb{name: "keep", version: "1.0", arch: "amd64"})
	e.signAndActivate(t, e.signed, "stable", s)
	pool := "/apt/signed/pool/h/hello/hello_1.0_amd64.deb"
	requireStatus(t, e.getMember(pool), http.StatusOK)

	rec := e.adminPost(e.signed, "remove", tokenAdmin, ref("hello", "1.0", "amd64"))
	requireStatus(t, rec, http.StatusOK)
	warnings, _ := decode(t, rec)["warnings"].([]any)
	if len(warnings) == 0 || !strings.Contains(warnings[0].(string), "signed") {
		t.Errorf("warnings = %v", warnings)
	}
	requireStatus(t, e.getMember(pool), http.StatusNotFound)
	// The signed index still lists it.
	if packages := string(e.readFile(t, "/apt/signed/dists/stable/main/binary-amd64/Packages")); !strings.Contains(packages, "Package: hello") {
		t.Errorf("the signed Packages changed before it was signed again:\n%s", packages)
	}

	e.signAndActivate(t, e.signed, "stable", s)
	if packages := string(e.readFile(t, "/apt/signed/dists/stable/main/binary-amd64/Packages")); strings.Contains(packages, "Package: hello") || !strings.Contains(packages, "Package: keep") {
		t.Errorf("Packages after the new snapshot is signed:\n%s", packages)
	}

	// The restore works the same way.
	rec = e.adminPost(e.signed, "restore", tokenAdmin, ref("hello", "1.0", "amd64"))
	requireStatus(t, rec, http.StatusOK)
	requireStatus(t, e.getMember(pool), http.StatusOK)
	e.signAndActivate(t, e.signed, "stable", s)
	if packages := string(e.readFile(t, "/apt/signed/dists/stable/main/binary-amd64/Packages")); !strings.Contains(packages, "Package: hello") {
		t.Errorf("Packages after the restore is signed:\n%s", packages)
	}
}

// failingStore makes the first publish of a package find its file deleted, as
// a cleanup running between the upload's write and its listing would.
type failingStore struct {
	aptpackage.Store
	deleteFirst func()
	calls       atomic.Int32
}

func (f *failingStore) PublishPackageChecked(ctx context.Context, tenantID, registryID, suite, component string, p aptpackage.Package, present func(context.Context) (bool, error)) (aptpackage.Package, []string, error) {
	if f.calls.Add(1) == 1 {
		f.deleteFirst()
	}
	return f.Store.PublishPackageChecked(ctx, tenantID, registryID, suite, component, p, present)
}

func TestUpload_WritesTheFileAgainWhenACleanupDeletedIt(t *testing.T) {
	e := newEnv(t)
	d := hello("1.0")
	data := d.bytes()
	key := aptpackage.PoolKey(e.hosted.ID, sha256Hex(data))
	store := &failingStore{Store: e.store, deleteFirst: func() { _ = e.blobs.Delete(context.Background(), key) }}
	e.handler.Store = store

	requireStatus(t, e.upload(t, e.hosted, uploadForm{data: data, suite: "stable"}), http.StatusCreated)
	if store.calls.Load() != 2 {
		t.Errorf("publish attempts = %d, want 2", store.calls.Load())
	}
	got := e.readFile(t, helloPool)
	if !bytes.Equal(got, data) {
		t.Error("the listed package does not serve its bytes")
	}
}

// fakeBlocklist blocks one package name, at one version when version is set.
type fakeBlocklist struct{ name, version string }

func (f fakeBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if _, blocked := f.Blocked(art.Name, art.Version); blocked {
		return policy.Verdict{Decision: policy.Block}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// HostedBlocks answers for the whole ecosystem, as the enterprise blocklist
// does.
func (f fakeBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return f, nil
}

func (f fakeBlocklist) Blocked(name, version string) (policy.Verdict, bool) {
	if name == f.name && (f.version == "" || version == f.version) {
		return policy.Verdict{Decision: policy.Block}, true
	}
	return policy.Verdict{}, false
}

func (f fakeBlocklist) Fingerprint() string { return f.name + "@" + f.version }

// A block on the version a suite lists offers the newest version it superseded
// instead, so apt installs that rather than finding nothing; unblocking lists
// the newer one again.
func TestServe_ABlockedNewestVersionListsTheOneBefore(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", hello("2.0"))
	const packagesPath = "/apt/corp/dists/stable/main/binary-amd64/Packages"
	version := func() string {
		t.Helper()
		packages := string(e.readFile(t, packagesPath))
		_, rest, ok := strings.Cut(packages, "Package: hello\n")
		if !ok {
			return ""
		}
		_, v, _ := strings.Cut(rest, "Version: ")
		v, _, _ = strings.Cut(v, "\n")
		return v
	}
	if got := version(); got != "2.0" {
		t.Fatalf("before the block the suite lists hello %q", got)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "hello", version: "2.0"}
	if got := version(); got != "1.0" {
		t.Fatalf("with 2.0 blocked the suite lists hello %q, want the superseded 1.0", got)
	}
	e.gateway.Blocklist = fakeBlocklist{name: "nothing"}
	if got := version(); got != "2.0" {
		t.Fatalf("after unblocking the suite lists hello %q", got)
	}
}

// A package blocked after it was listed is refused from then on and left out
// of the next snapshot's indexes, so apt never selects it; the other packages
// stay listed and served. Unblocking lists it again.
func TestServe_ABlockedPackageIsRefusedAndLeftOutOfTheIndex(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", hello("1.0"))
	e.publish(t, e.hosted, "stable", deb{name: "keep", version: "1.0", arch: "amd64"})
	const packagesPath = "/apt/corp/dists/stable/main/binary-amd64/Packages"
	if packages := string(e.readFile(t, packagesPath)); !strings.Contains(packages, "Package: hello") {
		t.Fatalf("Packages before the block:\n%s", packages)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "hello"}
	requireStatus(t, e.getMember(helloPool), http.StatusUnavailableForLegalReasons)
	requireStatus(t, e.getMember("/apt/corp/pool/k/keep/keep_1.0_amd64.deb"), http.StatusOK)
	packages := string(e.readFile(t, packagesPath))
	if strings.Contains(packages, "Package: hello") || !strings.Contains(packages, "Package: keep") {
		t.Fatalf("Packages after the block:\n%s", packages)
	}

	e.gateway.Blocklist = fakeBlocklist{name: "nothing"}
	if packages := string(e.readFile(t, packagesPath)); !strings.Contains(packages, "Package: hello") {
		t.Fatalf("Packages after unblocking:\n%s", packages)
	}
	requireStatus(t, e.getMember(helloPool), http.StatusOK)
}
