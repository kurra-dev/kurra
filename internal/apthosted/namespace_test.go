package apthosted_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// With strict mode on (the default of a hosted registry) an upload whose
// package name no reservation of the registry covers is refused with 403 in
// the admin API's error shape; exact and glob reservations admit what they
// cover; with strict mode off everything is admitted.
func TestStrictMode_UploadNeedsACoveringReservation(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	reg := e.newHosted(t, e.tenant, true)

	rec := e.uploadNamed(t, reg, "kurra-test")
	requireStatus(t, rec, http.StatusForbidden)
	for _, want := range []string{`"forbidden"`, `\"kurra-test\"`, "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was uploaded"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body %s does not mention %q", rec.Body.String(), want)
		}
	}
	if e.hasPackage(t, reg, "kurra-test") || e.everHostedHas(t, e.tenant, "kurra-test") {
		t.Fatal("a refused upload left a package or an ever-hosted record")
	}
	refused := e.auditEvents(audit.ActionHostedRefused)
	if len(refused) != 1 || !strings.Contains(refused[0].Detail, "status=403") || !strings.Contains(refused[0].Detail, `name="kurra-test"`) {
		t.Fatalf("refusal audit events = %+v", refused)
	}

	// An exact name admits it, and only it.
	e.mustReserve(t, reg, "kurra-test")
	e.mustUploadNamed(t, reg, "kurra-test")
	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusForbidden)

	// A glob admits what it matches.
	e.mustReserve(t, reg, "vfy-*")
	e.mustUploadNamed(t, reg, "vfy-sup")

	// Another registry's reservations admit nothing here.
	other := e.newHosted(t, e.tenant, true)
	e.mustReserve(t, other, "unrelated")
	requireStatus(t, e.uploadNamed(t, other, "vfy-other"), http.StatusForbidden)

	// With strict mode off everything is admitted.
	e.setStrict(t, other, false)
	e.mustUploadNamed(t, other, "vfy-other")
}

// A hosted registry refuses to upload without a reservation store: a missing
// store must not read as "nothing is reserved".
func TestStrictMode_NoStoreRefusesUploads(t *testing.T) {
	e := newEnv(t)
	e.handler.Reservations = nil
	requireStatus(t, e.uploadNamed(t, e.hosted, "kurra-test"), http.StatusInternalServerError)
	if e.hasPackage(t, e.hosted, "kurra-test") {
		t.Fatal("the upload went ahead without a reservation store")
	}
}

// The name of an uploaded package is recorded as hosted, and the tenant's
// mirrors then answer 403 for its .deb, a copy they cached earlier included,
// while the suite's metadata is still served and another tenant's mirror is
// not affected.
func TestEverHosted_UploadFeedsTheMirrorDenyList(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "unrelated")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	otherMirror := e.newMirror(t, e.otherTenant, newFakeRepo(t, "unrelated").URL)
	reg := e.newHosted(t, e.tenant, false)

	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusOK)
	otherPath := poolFile(otherMirror.Slug, "vfy-sup")
	requireStatus(t, e.get(otherPath, tokenOther), http.StatusOK)

	e.mustUploadNamed(t, reg, "vfy-sup")
	if !e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("the uploaded name was not recorded")
	}
	rec := e.getMember(poolFile(mirror.Slug, "vfy-sup"))
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "not served by mirror registries") {
		t.Errorf("deny body = %q", rec.Body.String())
	}
	requireStatus(t, e.getMember("/apt/"+mirror.Slug+"/"+repoInRelease), http.StatusOK)
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "other")), http.StatusOK)

	requireStatus(t, e.get(otherPath, tokenOther), http.StatusOK)
	if e.everHostedHas(t, e.otherTenant, "vfy-sup") {
		t.Fatal("the record leaked to another tenant")
	}
}

// A refused or invalid upload records nothing; a record that cannot be
// written does not undo an upload that is already served, is audited, and is
// healed by the next upload of the name.
func TestEverHosted_FailedUploadsRecordNothingAndFailedRecordsHeal(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	mirror := e.newMirror(t, e.tenant, newFakeRepo(t).URL)
	reg := e.newHosted(t, e.tenant, false)

	requireStatus(t, e.upload(t, reg, uploadForm{data: []byte("not a deb"), suite: "stable"}), http.StatusUnprocessableEntity)
	if hosted, _ := n.everHosted.Has(t.Context(), e.tenant, ecosystem.Apt, "not"); hosted {
		t.Fatal("an invalid upload was recorded")
	}

	recorder := &failingRecorder{next: n.denier}
	recorder.failures.Store(3)
	e.handler.EverHosted = recorder
	e.mustUploadNamed(t, reg, "vfy-sup")
	if recorder.calls.Load() != 3 {
		t.Fatalf("record attempts = %d, want 3", recorder.calls.Load())
	}
	if e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("the record was written although every attempt failed")
	}
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusOK)
	failed := e.auditEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0].Detail, `name="vfy-sup"`) {
		t.Fatalf("record failure audit events = %+v", failed)
	}
	requireStatus(t, e.getMember(hostedPoolFile(reg.Slug, "vfy-sup")), http.StatusOK)

	// Running the upload again is a conflict for the package, and heals the
	// record.
	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusConflict)
	if !e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("a re-run of the upload did not heal the record")
	}
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusForbidden)
}

// Two uploads of one name to two registries at once record the name once.
func TestEverHosted_ConcurrentFirstUploadsRecordOnce(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	a, b := e.newHosted(t, e.tenant, false), e.newHosted(t, e.tenant, false)

	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, reg := range []registries.Registry{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.uploadNamed(t, reg, "vfy-sup").Code
		}()
	}
	wg.Wait()
	if codes[0] != http.StatusCreated || codes[1] != http.StatusCreated {
		t.Fatalf("upload statuses = %v", codes)
	}
	page, err := n.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.Apt})
	if err != nil || len(page.Records) != 1 || page.Records[0].Name != "vfy-sup" {
		t.Fatalf("ever-hosted records = %+v, %v; want exactly vfy-sup", page.Records, err)
	}
}

// Uploading a name a mirror's cached Packages index lists is refused with a
// 409 that names the mirror and the override needed; a name only another
// package provides, a name that only starts like a listed one, and one the
// index does not list go through; a name already in the ever-hosted record is
// not looked up again; another tenant's mirrors are never asked.
func TestGuardrail_UploadOfAListedNameIsRefused(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg", "carrier")
	repo.setProvides("carrier", "provided-name")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	otherRepo := newFakeRepo(t, "pubpkg")
	e.newMirror(t, e.otherTenant, otherRepo.URL)
	e.cacheIndex(t, mirror, repoPackagesGz)
	reg := e.newHosted(t, e.tenant, false)
	before := len(repo.requests())

	rec := e.uploadNamed(t, reg, "pubpkg")
	requireStatus(t, rec, http.StatusConflict)
	for _, want := range []string{`\"pubpkg\"`, mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was uploaded"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body %s does not mention %q", rec.Body.String(), want)
		}
	}
	if strings.Contains(rec.Body.String(), "could not be reached") {
		t.Errorf("a reachable upstream was reported unreachable: %s", rec.Body.String())
	}
	if e.hasPackage(t, reg, "pubpkg") || e.everHostedHas(t, e.tenant, "pubpkg") {
		t.Fatal("a refused upload left a package or a record")
	}
	hits := repo.requests()[before:]
	if len(hits) != 1 || hits[0] != "/"+repoInRelease {
		t.Fatalf("lookup requests = %v, want the suite's InRelease only", hits)
	}
	if got := otherRepo.requests(); len(got) != 0 {
		t.Fatalf("another tenant's mirror was asked: %v", got)
	}

	// Only the package's own name counts: a package that provides it, and a
	// name that is a prefix of a listed one, are not the name.
	e.mustUploadNamed(t, reg, "provided-name")
	e.mustUploadNamed(t, reg, "pub")

	// A recorded name is not looked up again.
	before = len(repo.requests())
	requireStatus(t, e.uploadNamed(t, reg, "pub"), http.StatusConflict)
	if after := len(repo.requests()); after != before {
		t.Fatalf("a recorded name was looked up again: %v", repo.requests()[before:])
	}
}

// An index a client fetched under its checksum name is cached in the tenant's
// bucket, and a name it lists is refused like one in an index held in memory.
func TestGuardrail_ByHashIndexInTheBucketAnswers(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repo.byHashPath())
	reg := e.newHosted(t, e.tenant, false)

	rec := e.uploadNamed(t, reg, "pubpkg")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), mirror.Slug) {
		t.Errorf("body %s does not name the mirror", rec.Body.String())
	}
	e.mustUploadNamed(t, reg, "other")
}

// A by-hash file named by a SHA512 digest has a path too long for the cache
// key, which keeps only its hash; the index is still searched, and the suite's
// live check covers it.
func TestGuardrail_ByHashIndexWithAHashedCacheKeyAnswers(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repoInRelease)
	e.cacheIndex(t, mirror, repo.byHash512Path())
	reg := e.newHosted(t, e.tenant, false)

	rec := e.uploadNamed(t, reg, "pubpkg")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), mirror.Slug) || strings.Contains(rec.Body.String(), "could not be reached") {
		t.Errorf("body = %s", rec.Body.String())
	}
	e.mustUploadNamed(t, reg, "other")

	// With the upstream down the same index answers as a record.
	repo.setFailing(true)
	rec = e.uploadNamed(t, e.newHosted(t, e.tenant, false), "pubpkg")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "could not be reached") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

// A mirror no client has fetched an index through has nothing to look the
// name up in: the upload goes through and the upstream is not contacted.
func TestGuardrail_MirrorWithoutCachedIndexesIsNotAsked(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	e.newMirror(t, e.tenant, repo.URL)
	reg := e.newHosted(t, e.tenant, false)

	e.mustUploadNamed(t, reg, "pubpkg")
	if got := repo.requests(); len(got) != 0 {
		t.Fatalf("the upstream was asked: %v", got)
	}
	if len(e.auditEvents(audit.ActionGuardrailProbeUnavailable)) != 0 {
		t.Fatal("a mirror with nothing to search was reported as failed")
	}
}

// A recorded override lets the upload through, and the tenant's mirrors still
// refuse the name afterwards. A publisher cannot record one; the override can be
// listed and removed, and both are audited.
func TestGuardrail_OverrideAllowsTheUpload(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repoPackagesGz)
	reg := e.newHosted(t, e.tenant, false)
	requireStatus(t, e.uploadNamed(t, reg, "pubpkg"), http.StatusConflict)

	body := map[string]string{"ecosystem": "apt", "name": "pubpkg"}
	if rec := e.apiCall(http.MethodPut, "/shadow-overrides", tokenMember, body); rec.Code != http.StatusForbidden {
		t.Fatalf("a publisher recorded an override: %d %s", rec.Code, rec.Body.String())
	}
	requireStatus(t, e.apiCall(http.MethodPut, "/shadow-overrides", tokenAdmin, body), http.StatusOK)
	if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
		t.Fatal("the override was not audited")
	}

	e.mustUploadNamed(t, reg, "pubpkg")
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "pubpkg")), http.StatusForbidden)

	list := e.apiCall(http.MethodGet, "/shadow-overrides?ecosystem=apt", tokenAdmin, nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"pubpkg"`) {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	requireStatus(t, e.apiCall(http.MethodDelete, "/shadow-overrides?ecosystem=apt&name=pubpkg", tokenAdmin, nil), http.StatusNoContent)
	if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
		t.Fatal("the removal was not audited")
	}
}

// While a mirror's upstream cannot be asked, the indexes it holds still
// decide, and the refusal says so.
func TestGuardrail_UnreachableUpstreamFallsBackToCachedIndexes(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repoPackagesGz)
	reg := e.newHosted(t, e.tenant, false)
	repo.setFailing(true)

	rec := e.uploadNamed(t, reg, "pubpkg")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "could not be reached") || !strings.Contains(rec.Body.String(), mirror.Slug) {
		t.Errorf("body = %s", rec.Body.String())
	}

	// A name the held indexes do not list fails open and is audited.
	e.mustUploadNamed(t, reg, "other")
	warnings := e.auditEvents(audit.ActionGuardrailProbeUnavailable)
	if len(warnings) != 1 || !strings.Contains(warnings[0].Detail, mirror.ID) || !strings.Contains(warnings[0].Detail, `name="other"`) {
		t.Fatalf("probe warnings = %+v", warnings)
	}
}

// A suite the upstream no longer has is not searched: its indexes are the
// record of something no longer served.
func TestGuardrail_SuiteTheUpstreamNoLongerHasIsIgnored(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repoPackagesGz)
	reg := e.newHosted(t, e.tenant, false)
	repo.setNoSuite(true)

	e.mustUploadNamed(t, reg, "pubpkg")
	if len(e.auditEvents(audit.ActionGuardrailProbeUnavailable)) != 0 {
		t.Fatal("a removed suite was reported as an unreachable upstream")
	}
}

type reserveResult struct {
	Pattern  string                 `json:"pattern"`
	Warnings []reservations.Warning `json:"warnings"`
}

func (e *env) reserveResult(reg registries.Registry, pattern string, extra map[string]any) (int, reserveResult) {
	rec := e.reserveOn(reg, pattern, extra)
	var res reserveResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	return rec.Code, res
}

// Reserving a glob warns that the mirrors will refuse everything it covers; an
// exact name a mirror's index lists is refused unless the request carries the
// override, which is recorded and audited; a name nothing lists goes through
// without a warning.
func TestGuardrail_ReservationsWarnOrRefuse(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	repo := newFakeRepo(t, "pubpkg")
	mirror := e.newMirror(t, e.tenant, repo.URL)
	e.cacheIndex(t, mirror, repoPackagesGz)
	reg := e.newHosted(t, e.tenant, false)
	before := len(repo.requests())

	code, res := e.reserveResult(reg, "acme-*", nil)
	if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix {
		t.Fatalf("reserve acme-*: %d %+v", code, res)
	}
	if len(e.auditEvents(audit.ActionGuardrailPublicPrefix)) != 1 {
		t.Fatal("the prefix warning was not audited")
	}
	if got := repo.requests()[before:]; len(got) != 0 {
		t.Fatalf("a glob reservation asked the upstream: %v", got)
	}

	rec := e.reserveOn(reg, "pubpkg", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), mirror.Slug) || !strings.Contains(rec.Body.String(), string(rbac.PermissionRegistriesAdmin)) {
		t.Fatalf("exact listed name: %d %s", rec.Code, rec.Body.String())
	}
	if code, res := e.reserveResult(reg, "brand-new", nil); code != http.StatusCreated || len(res.Warnings) != 0 {
		t.Fatalf("brand-new: %d %+v", code, res)
	}
	if code, _ := e.reserveResult(reg, "other-*", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
		t.Fatalf("override on a glob: %d, want 422", code)
	}
	if code, _ := e.reserveResult(reg, "pubpkg", map[string]any{"shadow_public_override": true}); code != http.StatusCreated {
		t.Fatalf("override with a reservation: %d", code)
	}
	if ov, ok, _ := n.overrides.Get(t.Context(), e.tenant, ecosystem.Apt, "pubpkg"); !ok || ov.OverrideBy == "" {
		t.Fatalf("override not recorded: %+v %v", ov, ok)
	}
	if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
		t.Fatal("the override was not audited")
	}

	// It covers the upload of the name under strict mode.
	e.setStrict(t, reg, true)
	e.mustUploadNamed(t, reg, "pubpkg")
}

// A reservation cannot cover a package name another hosted registry of the
// organization already holds, until that package is purged.
func TestReservations_CannotCoverANameAnotherRegistryHolds(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	holder := e.newHosted(t, e.tenant, false)
	other := e.newHosted(t, e.tenant, true)
	e.mustUploadNamed(t, holder, "vfy-sup")

	for _, pattern := range []string{"vfy-*", "vfy-sup"} {
		if rec := e.reserveOn(other, pattern, nil); rec.Code != http.StatusConflict {
			t.Fatalf("reserve %q over a held name: %d %s", pattern, rec.Code, rec.Body.String())
		}
	}
	e.mustReserve(t, other, "kurra-*")

	sup := ref("vfy-sup", "1.0", "amd64")
	e.remove(t, holder, sup)
	if rec := e.reserveOn(other, "vfy-*", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reserve over a removed but retained name: %d", rec.Code)
	}
	requireStatus(t, e.adminPost(holder, "purge", tokenAdmin, sup), http.StatusOK)
	e.mustReserve(t, other, "vfy-*")
}

// Releasing a name from the ever-hosted record works under a lapsed license,
// like removal: it needs the versions purged (or a confirmation), and the
// tenant's mirrors serve the name again afterwards. While the license is
// lapsed, uploads are refused and the mirrors keep denying the name.
func TestEverHosted_ReleaseUnderALapsedLicense(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t)
	mirror := e.newMirror(t, e.tenant, newFakeRepo(t).URL)
	reg := e.newHosted(t, e.tenant, false)
	e.mustUploadNamed(t, reg, "vfy-sup")
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusForbidden)

	e.ent.licensed.Store(false)
	rec := e.uploadNamed(t, reg, "kurra-test")
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Errorf("lapsed upload body = %s", rec.Body.String())
	}
	if e.hasPackage(t, reg, "kurra-test") || e.everHostedHas(t, e.tenant, "kurra-test") {
		t.Fatal("an unlicensed upload was stored or recorded")
	}
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusForbidden)

	release := "/ever-hosted?ecosystem=apt&name=vfy-sup"
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenAdmin, nil), http.StatusConflict)
	sup := ref("vfy-sup", "1.0", "amd64")
	e.remove(t, reg, sup)
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenAdmin, nil), http.StatusConflict)
	requireStatus(t, e.adminPost(reg, "purge", tokenAdmin, sup), http.StatusOK)
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenMember, nil), http.StatusForbidden)
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenAdmin, nil), http.StatusNoContent)
	if len(e.auditEvents(audit.ActionEverHostedRelease)) != 1 {
		t.Fatal("the release was not audited")
	}
	requireStatus(t, e.getMember(poolFile(mirror.Slug, "vfy-sup")), http.StatusOK)
}
