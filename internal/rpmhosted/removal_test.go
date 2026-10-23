package rpmhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// The packages the removal tests use: kurra-test 1.0.0-1 noarch and the
// vfy-sup 1.0-1 noarch package of the header parser's corpus.
const (
	kurraTestFile = "kurra-test-1.0.0-1.noarch.rpm"
	supFile       = "vfy-sup-1.0-1.noarch.rpm"
)

var (
	kurraTest = map[string]any{"name": "kurra-test", "version": "1.0.0", "release": "1", "arch": "noarch"}
	sup       = map[string]any{"name": "vfy-sup", "version": "1.0", "release": "1", "arch": "noarch"}
)

func (e *env) adminPath(reg registries.Registry, action string) string {
	return "/api/v1/tenants/" + reg.TenantID + "/registries/" + reg.ID + "/rpm-packages/" + action
}

func (e *env) adminCall(reg registries.Registry, action, token string, body map[string]any) *httptest.ResponseRecorder {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return e.adminRequest(http.MethodPost, e.adminPath(reg, action), token, raw)
}

func (e *env) mustAdmin(t *testing.T, reg registries.Registry, want int, action, token string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.adminCall(reg, action, token, body)
	if rec.Code != want {
		t.Fatalf("%s %v: status = %d, want %d, body = %s", action, body, rec.Code, want, rec.Body.String())
	}
	return rec
}

func with(body map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range body {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

type adminResult struct {
	Name     string   `json:"name"`
	Epoch    int      `json:"epoch"`
	Version  string   `json:"version"`
	Release  string   `json:"release"`
	Arch     string   `json:"arch"`
	Filename string   `json:"filename"`
	State    string   `json:"state"`
	Warnings []string `json:"warnings"`
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) adminResult {
	t.Helper()
	var r adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

// primary is the primary.xml the registry serves at the moment.
func (e *env) primary(t *testing.T, slug string) string {
	t.Helper()
	rec := e.getMember("/rpm/" + slug + "/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	rec = e.getMember("/rpm/" + slug + "/repodata/" + metadataName(t, rec.Body.String(), "primary"))
	requireStatus(t, rec, http.StatusOK)
	return string(gunzip(t, rec.Body.Bytes()))
}

// requireGone requires the package file to answer 404 on GET and HEAD.
func (e *env) requireGone(t *testing.T, slug, file string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/rpm/"+slug+"/Packages/"+file, nil)
		req.SetBasicAuth("token", tokenMember)
		if rec := serve(e.router, req); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d, want 404", method, file, rec.Code)
		}
	}
}

func (e *env) requireServed(t *testing.T, slug, file string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/rpm/"+slug+"/Packages/"+file, nil)
		req.SetBasicAuth("token", tokenMember)
		if rec := serve(e.router, req); rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d, want 200", method, file, rec.Code)
		}
	}
}

// A removed package answers 404 on every download at once and leaves the
// repodata, the other package is untouched, the same package cannot be
// uploaded again, nothing reaches a mirror, and the file is kept.
func TestRemoval_PackageIsGone(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	if p := e.primary(t, hostedSlug); !strings.Contains(p, "<name>kurra-test</name>") || !strings.Contains(p, "<name>vfy-sup</name>") {
		t.Fatalf("primary before removal: %s", p)
	}
	hits := e.upstreamHits.Load()

	res := decodeResult(t, e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest))
	if res.Name != "kurra-test" || res.State != "removed" || res.Filename != kurraTestFile || len(res.Warnings) != 0 {
		t.Fatalf("remove result = %+v", res)
	}

	e.requireGone(t, hostedSlug, kurraTestFile)
	e.requireServed(t, hostedSlug, supFile)
	if p := e.primary(t, hostedSlug); strings.Contains(p, "<name>kurra-test</name>") || !strings.Contains(p, "<name>vfy-sup</name>") {
		t.Fatalf("primary after removal: %s", p)
	}
	if rec := e.upload(t, e.hosted, testRPM(t)); rec.Code != http.StatusConflict {
		t.Fatalf("upload of the removed package = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "remove", tokenAdmin, kurraTest)
	if ok, _ := e.blobs.Exists(context.Background(), rpmpackage.BlobKey(e.hosted.ID, sha256Hex(testRPM(t)))); !ok {
		t.Fatal("a removal deleted the file")
	}
	if e.upstreamHits.Load() != hits {
		t.Fatal("a removed package reached a mirror")
	}
}

// Restore brings a package back inside the retention window, lists it again
// and clears its tombstone; past the window, for a package that is not
// removed and for an unknown one it refuses.
func TestRemoval_Restore(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustAdmin(t, e.hosted, http.StatusConflict, "restore", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "restore", tokenAdmin, with(kurraTest, "name", "nope"))
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)

	// Past retention (the default is 30 days).
	if _, err := e.database.NewRaw(`UPDATE rpm_packages SET removed_at = removed_at - interval '31 days' WHERE registry_id = ?`, e.hosted.ID).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.mustAdmin(t, e.hosted, http.StatusConflict, "restore", tokenAdmin, kurraTest)
	if _, err := e.database.NewRaw(`UPDATE rpm_packages SET removed_at = now() WHERE registry_id = ?`, e.hosted.ID).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}

	res := decodeResult(t, e.mustAdmin(t, e.hosted, http.StatusOK, "restore", tokenAdmin, kurraTest))
	if res.State != "ready" || res.Filename != kurraTestFile {
		t.Fatalf("restore result = %+v", res)
	}
	e.requireServed(t, hostedSlug, kurraTestFile)
	if p := e.primary(t, hostedSlug); !strings.Contains(p, "<name>kurra-test</name>") {
		t.Fatalf("primary after the restore: %s", p)
	}
	// The tombstone is gone, so the removal can be repeated, and it is a
	// published package again, not a removed one.
	e.mustAdmin(t, e.hosted, http.StatusConflict, "restore", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
}

// Purge deletes the file and keeps a permanent tombstone: the package cannot
// be restored or uploaded again, and a purge needs a removed package.
func TestRemoval_PurgeDeletesTheFileAndKeepsTheTombstone(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	e.mustAdmin(t, e.hosted, http.StatusConflict, "purge", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	objects := e.blobs.Len()

	res := decodeResult(t, e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest))
	if res.State != "purged" {
		t.Fatalf("purge result = %+v", res)
	}
	if e.blobs.Len() != objects-1 {
		t.Fatalf("objects = %d, want %d: the purge deletes the file", e.blobs.Len(), objects-1)
	}
	e.requireGone(t, hostedSlug, kurraTestFile)
	e.requireServed(t, hostedSlug, supFile)
	e.mustAdmin(t, e.hosted, http.StatusConflict, "restore", tokenAdmin, kurraTest)
	if rec := e.upload(t, e.hosted, testRPM(t)); rec.Code != http.StatusConflict {
		t.Fatalf("upload after a purge = %d, want 409", rec.Code)
	}
	// Repeatable.
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
}

// With tenant signing the signed repomd.xml keeps listing the removed package
// until the tenant signs the new snapshot, while its file is gone at once; the
// response says so. Signing the new snapshot drops it from the repodata.
func TestRemoval_TenantSigningKeepsTheSignedListingUntilANewSnapshotIsSigned(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t))
	_, repomd := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusOK)

	res := decodeResult(t, e.mustAdmin(t, e.signed, http.StatusOK, "remove", tokenAdmin, kurraTest))
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "repodata still lists this package until a new snapshot is signed") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	e.requireGone(t, signedSlug, kurraTestFile)
	if p := e.primary(t, signedSlug); !strings.Contains(p, "<name>kurra-test</name>") {
		t.Fatalf("the signed repodata no longer lists the package before a new snapshot is signed: %s", p)
	}

	revision, pending := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "revision="+itoa(revision), s.sign(t, pending)), http.StatusOK)
	if p := e.primary(t, signedSlug); strings.Contains(p, "<name>kurra-test</name>") {
		t.Fatalf("the repodata lists the package after the new snapshot was signed: %s", p)
	}

	// A restore needs a signature too before the listing returns.
	res = decodeResult(t, e.mustAdmin(t, e.signed, http.StatusOK, "restore", tokenAdmin, kurraTest))
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "only once a new snapshot is signed") {
		t.Fatalf("restore warnings = %v", res.Warnings)
	}
	e.requireServed(t, signedSlug, kurraTestFile)
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Removal and restore need registries:admin, purge registries:hard_delete; a
// publisher and a reader are refused, and so is an administrator of another
// tenant.
func TestRemoval_Permissions(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	for _, token := range []string{tokenMember, tokenReader, tokenOther, ""} {
		want := http.StatusForbidden
		if token == "" {
			want = http.StatusUnauthorized
		}
		for _, action := range []string{"remove", "restore", "purge"} {
			if rec := e.adminCall(e.hosted, action, token, kurraTest); rec.Code != want {
				t.Fatalf("%s as %q = %d, want %d", action, token, rec.Code, want)
			}
		}
	}
	e.requireServed(t, hostedSlug, kurraTestFile)
	// rpm:delete removes, which the publisher's rpm:publish does not; restoring
	// stays registries:admin.
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenDeleter, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusForbidden, "restore", tokenDeleter, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "restore", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
}

// The routes act only on a hosted RPM registry of the caller's own tenant.
func TestRemoval_RegistryAndTenantScope(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.signed, testRPM(t))
	e.mustAdmin(t, e.mirror, http.StatusConflict, "remove", tokenAdmin, kurraTest)

	// Another tenant's registry through this tenant's path is unknown.
	foreign := e.otherHosted
	foreign.TenantID = e.tenant
	for _, action := range []string{"remove", "restore", "purge"} {
		e.mustAdmin(t, foreign, http.StatusNotFound, action, tokenAdmin, kurraTest)
	}
	// And the other tenant's path is forbidden to this tenant's administrator.
	e.mustAdmin(t, e.otherHosted, http.StatusForbidden, "remove", tokenAdmin, kurraTest)

	// A removal in one registry leaves the same package of a second alone.
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.requireGone(t, hostedSlug, kurraTestFile)
	req := httptest.NewRequest(http.MethodGet, "/rpm/"+signedSlug+"/Packages/"+kurraTestFile, nil)
	req.SetBasicAuth("token", tokenMember)
	if rec := serve(e.router, req); rec.Code == http.StatusNotFound {
		t.Fatal("removing a package in one registry removed it from another")
	}
}

// The body is validated: a malformed one is a 400, a bad reference a 422, and
// the epoch must match the stored one (0 when left out).
func TestRemoval_ValidatesTheBody(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	if rec := e.adminRequest(http.MethodPost, e.adminPath(e.hosted, "remove"), tokenAdmin, []byte("{not json")); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", rec.Code)
	}
	for _, bad := range []map[string]any{
		with(kurraTest, "name", ""),
		with(kurraTest, "name", "bad name"),
		with(kurraTest, "version", ""),
		with(kurraTest, "release", ""),
		with(kurraTest, "arch", "x/y"),
		with(kurraTest, "epoch", -1),
		with(kurraTest, "version", "1.0!"),
	} {
		for _, action := range []string{"remove", "restore", "purge"} {
			if rec := e.adminCall(e.hosted, action, tokenAdmin, bad); rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("%s %v = %d, want 422: %s", action, bad, rec.Code, rec.Body.String())
			}
		}
	}
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "remove", tokenAdmin, with(kurraTest, "epoch", 5))
	e.requireServed(t, hostedSlug, kurraTestFile)
	// Another spelling of the version is the same package.
	res := decodeResult(t, e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, with(kurraTest, "version", "1.00.0", "epoch", 0)))
	if res.Version != "1.0.0" {
		t.Fatalf("result = %+v", res)
	}
}

// Removal, restore and purge are not license gated, while an upload is.
func TestRemoval_NotGatedByTheLicense(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.ent.licensed.Store(false)
	if rec := e.upload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")); rec.Code != http.StatusForbidden {
		t.Fatalf("upload while lapsed = %d, want 403", rec.Code)
	}
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.requireGone(t, hostedSlug, kurraTestFile)
	e.mustAdmin(t, e.hosted, http.StatusOK, "restore", tokenAdmin, kurraTest)
	e.requireServed(t, hostedSlug, kurraTestFile)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
}

// Purge works on a removed registry, where the other routes find nothing.
func TestRemoval_PurgeAllowedOnARemovedRegistry(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	objects := e.blobs.Len()
	if _, err := e.deps.Registries.Remove(context.Background(), e.tenant, e.hosted.ID); err != nil {
		t.Fatalf("remove registry: %v", err)
	}
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "restore", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
	if e.blobs.Len() != objects-1 {
		t.Fatalf("objects = %d, want %d", e.blobs.Len(), objects-1)
	}
}

// Every change is audited under the registry and the actor; refused calls are
// not.
func TestRemoval_AuditsEveryChange(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.audits.take()

	e.mustAdmin(t, e.hosted, http.StatusForbidden, "remove", tokenMember, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusNotFound, "remove", tokenAdmin, with(kurraTest, "name", "nope"))
	if got := e.audits.take(); len(got) != 0 {
		t.Fatalf("refused calls were audited: %+v", got)
	}

	only := func(wantAction string, wantDetail ...string) audit.Event {
		t.Helper()
		got := e.audits.take()
		if len(got) != 1 || got[0].Action != wantAction || got[0].TenantID != e.tenant || got[0].Actor != "user-admin" {
			t.Fatalf("events = %+v, want one %s", got, wantAction)
		}
		for _, d := range append(wantDetail, "registry_id="+e.hosted.ID, "ecosystem=rpm", "outcome=success") {
			if !strings.Contains(got[0].Detail, d) {
				t.Fatalf("detail %q lacks %q", got[0].Detail, d)
			}
		}
		return got[0]
	}
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	only(audit.ActionHostedDelete, "via=admin", "state=removed", `version="1.0.0-1.noarch"`)
	e.mustAdmin(t, e.hosted, http.StatusOK, "restore", tokenAdmin, kurraTest)
	only(audit.ActionHostedRestore, "via=admin")
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.audits.take()
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
	only(audit.ActionHostedPurge, "via=admin")
}

// The handler answers the ever-hosted release question across every hosted
// registry of the tenant.
func TestRemoval_AllVersionsPurged(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	purged := func(name string) bool {
		ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, ecosystem.RPM, name)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if ok, err := e.handler.AllVersionsPurged(ctx, e.tenant, ecosystem.NPM, "kurra-test"); err != nil || ok {
		t.Fatalf("a different ecosystem reports purged = %v, %v", ok, err)
	}
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.signed, testRPM(t))
	if purged("kurra-test") {
		t.Fatal("published packages count as purged")
	}
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.hosted, http.StatusOK, "purge", tokenAdmin, kurraTest)
	if purged("kurra-test") {
		t.Fatal("the name was released while the second registry still holds it")
	}
	e.mustAdmin(t, e.signed, http.StatusOK, "remove", tokenAdmin, kurraTest)
	e.mustAdmin(t, e.signed, http.StatusOK, "purge", tokenAdmin, kurraTest)
	if !purged("kurra-test") {
		t.Fatal("every package purged, but the name is not released")
	}
	if ok, _ := e.handler.AllVersionsPurged(ctx, e.otherTenant, ecosystem.RPM, "kurra-test"); !ok {
		t.Fatal("another tenant's packages count")
	}
}

// A removal racing uploads of the same package ends removed and never served,
// whatever the interleaving.
func TestRemoval_RacingUploads(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 6 {
			_ = e.upload(t, e.hosted, testRPM(t))
		}
	}()
	time.Sleep(5 * time.Millisecond)
	e.mustAdmin(t, e.hosted, http.StatusOK, "remove", tokenAdmin, kurraTest)
	<-done
	e.requireGone(t, hostedSlug, kurraTestFile)
	if rec := e.upload(t, e.hosted, testRPM(t)); rec.Code != http.StatusConflict {
		t.Fatalf("upload after the removal = %d, want 409", rec.Code)
	}
}
