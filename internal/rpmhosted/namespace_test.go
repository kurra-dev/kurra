package rpmhosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	rpmregistry "github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// rpmFixture returns the bytes of the test package called name.
func rpmFixture(t *testing.T, name string) []byte {
	t.Helper()
	switch name {
	case "kurra-test":
		return testRPM(t)
	case "vfy-sup":
		return headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")
	case "vfy-rich":
		return headerFixture(t, "unsigned-v4.vfy-rich-2.5_git1-7.fc44.noarch.rpm")
	}
	t.Fatalf("no fixture for %q", name)
	return nil
}

func (e *env) uploadNamed(t *testing.T, reg registries.Registry, name string) *httptest.ResponseRecorder {
	t.Helper()
	return e.upload(t, reg, rpmFixture(t, name))
}

func (e *env) mustUploadNamed(t *testing.T, reg registries.Registry, name string) *httptest.ResponseRecorder {
	t.Helper()
	rec := e.uploadNamed(t, reg, name)
	requireStatus(t, rec, http.StatusCreated)
	return rec
}

// cacheListing makes the tenant's mirror fetch and cache the repository's
// package listing, the way a client refreshing its metadata does, and also
// fetches repomd.xml when withRepomd is set.
func (e *env) cacheListing(t *testing.T, withRepomd bool) {
	t.Helper()
	primary := e.namespace.repo.primaryPath()
	if withRepomd {
		rec := e.mirrorGet("/repodata/repomd.xml")
		requireStatus(t, rec, http.StatusOK)
		var err error
		if primary, err = rpmregistry.PrimaryLocation(rec.Body.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	requireStatus(t, e.mirrorGet("/"+primary), http.StatusOK)
}

func mirrorFile(name string) string { return "/Packages/" + name + "-1.0-1.noarch.rpm" }

// With strict mode on (the default of a hosted registry) an upload whose
// package name no reservation of the registry covers is refused with 403 in
// the admin API's error shape; exact and glob reservations admit what they
// cover, names compare case-sensitively; with strict mode off everything is
// admitted.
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

	// Names are case-sensitive: a reservation spelled with a capital does not
	// cover the lower-case name.
	capital := e.newHosted(t, e.tenant, true)
	e.mustReserve(t, capital, "Vfy-rich")
	requireStatus(t, e.uploadNamed(t, capital, "vfy-rich"), http.StatusForbidden)

	// Another registry's reservations admit nothing here.
	other := e.newHosted(t, e.tenant, true)
	e.mustReserve(t, other, "unrelated")
	requireStatus(t, e.uploadNamed(t, other, "vfy-rich"), http.StatusForbidden)

	// With strict mode off everything is admitted.
	e.setStrict(t, other, false)
	e.mustUploadNamed(t, other, "vfy-rich")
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
// mirrors then answer 403 for it, a copy they cached earlier included, while
// repository metadata is still served and another tenant's mirror is not
// affected.
func TestEverHosted_UploadFeedsTheMirrorDenyList(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "unrelated")
	reg := e.newHosted(t, e.tenant, false)

	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusOK)
	otherPath := "/rpm/" + n.otherMirror.Slug + mirrorFile("vfy-sup")
	requireStatus(t, e.get(otherPath, tokenOther), http.StatusOK)

	e.mustUploadNamed(t, reg, "vfy-sup")
	if !e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("the uploaded name was not recorded")
	}
	rec := e.mirrorGet(mirrorFile("vfy-sup"))
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "not served by mirror registries") {
		t.Errorf("deny body = %q", rec.Body.String())
	}
	requireStatus(t, e.mirrorGet("/repodata/repomd.xml"), http.StatusOK)
	requireStatus(t, e.mirrorGet(mirrorFile("other")), http.StatusOK)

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
	reg := e.newHosted(t, e.tenant, false)

	requireStatus(t, e.upload(t, reg, []byte("not an rpm")), http.StatusUnprocessableEntity)
	if hosted, _ := n.everHosted.Has(t.Context(), e.tenant, ecosystem.RPM, "not"); hosted {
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
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusOK)
	failed := e.auditEvents(audit.ActionEverHostedRecordFailed)
	if len(failed) != 1 || !strings.Contains(failed[0].Detail, `name="vfy-sup"`) {
		t.Fatalf("record failure audit events = %+v", failed)
	}
	e.requirePackageServed(t, reg, "vfy-sup")

	// Running the upload again is a conflict for the package, and heals the
	// record.
	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusConflict)
	if !e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("a re-run of the upload did not heal the record")
	}
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusForbidden)
}

func (e *env) requirePackageServed(t *testing.T, reg registries.Registry, name string) {
	t.Helper()
	e.requireServed(t, reg.Slug, name+"-1.0-1.noarch.rpm")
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
	page, err := n.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: ecosystem.RPM})
	if err != nil || len(page.Records) != 1 || page.Records[0].Name != "vfy-sup" {
		t.Fatalf("ever-hosted records = %+v, %v; want exactly vfy-sup", page.Records, err)
	}
}

// Uploading a name a mirror's package listing has is refused with a 409 that
// names the mirror and the override needed; a name only some other package
// provides, one spelled differently, and one the listing does not have go
// through; a name already in the ever-hosted record is not looked up again;
// another tenant's mirrors are never asked.
func TestGuardrail_UploadOfAListedNameIsRefused(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup", "carrier")
	reg := e.newHosted(t, e.tenant, false)

	rec := e.uploadNamed(t, reg, "vfy-sup")
	requireStatus(t, rec, http.StatusConflict)
	for _, want := range []string{`\"vfy-sup\"`, n.mirror.Slug, string(rbac.PermissionRegistriesAdmin), "shadow_public_override", "Nothing was uploaded"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("body %s does not mention %q", rec.Body.String(), want)
		}
	}
	if e.hasPackage(t, reg, "vfy-sup") || e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("a refused upload left a package or a record")
	}
	hits := n.repo.requests()
	if len(hits) != 2 || hits[0] != "/repodata/repomd.xml" || !strings.HasSuffix(hits[1], "-primary.xml.gz") {
		t.Fatalf("lookup requests = %v, want repomd.xml and the primary listing", hits)
	}
	if got := n.otherRepo.requests(); len(got) != 0 {
		t.Fatalf("another tenant's mirror was asked: %v", got)
	}

	// Only the package's own name counts: a package that provides it, and a
	// different spelling, are not the name.
	n.repo.setProvides("carrier", "kurra-test")
	e.mustUploadNamed(t, reg, "kurra-test")
	n.repo.setNames("VFY-SUP", "carrier")
	e.mustUploadNamed(t, reg, "vfy-sup")

	// A recorded name is not looked up again.
	before := len(n.repo.requests())
	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusConflict)
	if after := len(n.repo.requests()); after != before {
		t.Fatalf("a recorded name was looked up again: %v", n.repo.requests()[before:])
	}
}

// A repository whose listing is not named by its checksum is read live, and a
// name it does not list goes through.
func TestGuardrail_ListingWithoutAChecksumIsReadLive(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	n.repo.unhashed = true
	reg := e.newHosted(t, e.tenant, false)

	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusConflict)
	hits := n.repo.requests()
	if len(hits) != 2 || hits[1] != "/repodata/primary.xml.gz" {
		t.Fatalf("lookup requests = %v", hits)
	}
	e.mustUploadNamed(t, reg, "kurra-test")
	if len(e.auditEvents(audit.ActionGuardrailProbeUnavailable)) != 0 {
		t.Fatal("a readable listing was reported as unavailable")
	}
}

// Mirrors that share an upstream and a credential are asked once, and the
// refusal names every one of them.
func TestGuardrail_MirrorsSharingAnUpstreamAreAskedOnce(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	second := e.newMirror(t, e.tenant, n.repo.URL)
	reg := e.newHosted(t, e.tenant, false)

	rec := e.uploadNamed(t, reg, "vfy-sup")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), n.mirror.Slug) || !strings.Contains(rec.Body.String(), second.Slug) {
		t.Errorf("body %s does not name both mirrors", rec.Body.String())
	}
	if hits := n.repo.requests(); len(hits) != 2 {
		t.Fatalf("a shared upstream was asked %d times, want repomd.xml and the listing once: %v", len(hits), hits)
	}
}

// An administrator can record an override for a name: the upload then goes
// through, and the tenant's mirrors still refuse the name afterwards. A publisher
// cannot record one; the override can be listed and removed, and both are
// audited.
func TestGuardrail_OverrideAllowsTheUpload(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t, "vfy-sup")
	reg := e.newHosted(t, e.tenant, false)
	requireStatus(t, e.uploadNamed(t, reg, "vfy-sup"), http.StatusConflict)

	body := map[string]string{"ecosystem": "rpm", "name": "vfy-sup"}
	if rec := e.apiCall(http.MethodPut, "/shadow-overrides", tokenMember, body); rec.Code != http.StatusForbidden {
		t.Fatalf("a publisher recorded an override: %d %s", rec.Code, rec.Body.String())
	}
	requireStatus(t, e.apiCall(http.MethodPut, "/shadow-overrides", tokenAdmin, body), http.StatusOK)
	if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
		t.Fatal("the override was not audited")
	}

	e.mustUploadNamed(t, reg, "vfy-sup")
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusForbidden)

	list := e.apiCall(http.MethodGet, "/shadow-overrides?ecosystem=rpm", tokenAdmin, nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"vfy-sup"`) {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	requireStatus(t, e.apiCall(http.MethodDelete, "/shadow-overrides?ecosystem=rpm&name=vfy-sup", tokenAdmin, nil), http.StatusNoContent)
	if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
		t.Fatal("the removal was not audited")
	}
}

// While a mirror's upstream is down but the mirror still holds the last
// repomd.xml it served (it serves it stale), the lookup is answered from the
// package listing the mirror cached.
func TestGuardrail_StaleMetadataAnswersFromTheCachedListing(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	reg := e.newHosted(t, e.tenant, false)

	e.cacheListing(t, true)
	n.repo.setFailing(true)

	rec := e.uploadNamed(t, reg, "vfy-sup")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "serves it") {
		t.Fatalf("refusal = %s", rec.Body.String())
	}
	e.mustUploadNamed(t, reg, "kurra-test")
}

// When a mirror's upstream cannot be asked and it holds no repomd.xml, the
// package listings the mirror cached earlier decide: a name in one refuses
// like a found name, a name in none fails open with an audited warning that
// names the mirror.
func TestGuardrail_UnreachableUpstreamFallsBackToCachedListings(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	reg := e.newHosted(t, e.tenant, false)

	e.cacheListing(t, false)
	n.repo.setFailing(true)

	rec := e.uploadNamed(t, reg, "vfy-sup")
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "cache holds a record") {
		t.Fatalf("refusal = %s, want a record found in the cache", rec.Body.String())
	}
	if e.hasPackage(t, reg, "vfy-sup") || e.everHostedHas(t, e.tenant, "vfy-sup") {
		t.Fatal("a refused upload was stored or recorded")
	}

	e.mustUploadNamed(t, reg, "kurra-test")
	if !e.everHostedHas(t, e.tenant, "kurra-test") {
		t.Fatal("an upload that failed open must still be recorded")
	}
	var found bool
	for _, ev := range e.auditEvents(audit.ActionGuardrailProbeUnavailable) {
		found = found || (strings.Contains(ev.Detail, "kurra-test") && strings.Contains(ev.Detail, n.mirror.ID))
	}
	if !found {
		t.Fatalf("no audit warning naming the name and the failed mirror: %+v", e.auditEvents(audit.ActionGuardrailProbeUnavailable))
	}
}

// With no cached listing at all an unreachable upstream also fails open.
func TestGuardrail_UnreachableUpstreamWithNothingCachedFailsOpen(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	reg := e.newHosted(t, e.tenant, false)
	n.repo.setFailing(true)

	e.mustUploadNamed(t, reg, "vfy-sup")
	if len(e.auditEvents(audit.ActionGuardrailProbeUnavailable)) != 1 {
		t.Fatalf("probe warnings = %+v", e.auditEvents(audit.ActionGuardrailProbeUnavailable))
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
// exact name a mirror's listing has is refused unless the request carries the
// override, which is recorded and audited; a name nothing lists goes through
// without a warning.
func TestGuardrail_ReservationsWarnOrRefuse(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t, "vfy-sup")
	reg := e.newHosted(t, e.tenant, false)

	code, res := e.reserveResult(reg, "acme-*", nil)
	if code != http.StatusCreated || len(res.Warnings) != 1 || res.Warnings[0].Kind != reservations.WarnPublicPrefix {
		t.Fatalf("reserve acme-*: %d %+v", code, res)
	}
	if len(e.auditEvents(audit.ActionGuardrailPublicPrefix)) != 1 {
		t.Fatal("the prefix warning was not audited")
	}
	if got := n.repo.requests(); len(got) != 0 {
		t.Fatalf("a glob reservation asked the upstream: %v", got)
	}

	rec := e.reserveOn(reg, "vfy-sup", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), n.mirror.Slug) || !strings.Contains(rec.Body.String(), string(rbac.PermissionRegistriesAdmin)) {
		t.Fatalf("exact listed name: %d %s", rec.Code, rec.Body.String())
	}
	if code, res := e.reserveResult(reg, "brand-new", nil); code != http.StatusCreated || len(res.Warnings) != 0 {
		t.Fatalf("brand-new: %d %+v", code, res)
	}
	if code, _ := e.reserveResult(reg, "other-*", map[string]any{"shadow_public_override": true}); code != http.StatusUnprocessableEntity {
		t.Fatalf("override on a glob: %d, want 422", code)
	}
	if code, _ := e.reserveResult(reg, "vfy-sup", map[string]any{"shadow_public_override": true}); code != http.StatusCreated {
		t.Fatalf("override with a reservation: %d", code)
	}
	if ov, ok, _ := n.overrides.Get(t.Context(), e.tenant, ecosystem.RPM, "vfy-sup"); !ok || ov.OverrideBy == "" {
		t.Fatalf("override not recorded: %+v %v", ov, ok)
	}
	if len(e.auditEvents(audit.ActionShadowOverrideSet)) != 1 {
		t.Fatal("the override was not audited")
	}

	// It covers the upload of the name under strict mode.
	e.setStrict(t, reg, true)
	e.mustUploadNamed(t, reg, "vfy-sup")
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

	e.mustAdmin(t, holder, http.StatusOK, "remove", tokenAdmin, sup)
	if rec := e.reserveOn(other, "vfy-*", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reserve over a removed but retained name: %d", rec.Code)
	}
	e.mustAdmin(t, holder, http.StatusOK, "purge", tokenAdmin, sup)
	e.mustReserve(t, other, "vfy-*")
}

// A package that provides or obsoletes a name another hosted registry
// reserves is accepted, with a warning in the response and an audit event for
// each such name; the registry's own reservations do not warn, another
// tenant's reservation is reported without naming its registry or pattern, and
// a package without matches carries no warnings.
func TestReservations_ProvidesAndObsoletesOfReservedNamesWarn(t *testing.T) {
	e := newEnv(t)
	n := e.enableNamespace(t)
	holder := e.newHosted(t, e.tenant, false)
	target := e.newHosted(t, e.tenant, false)
	e.mustReserve(t, holder, "vfy-virtual")
	e.mustReserve(t, holder, "vfy-old")
	e.mustReserve(t, target, "vfy-rich")
	if _, err := n.reservations.Add(t.Context(), e.otherTenant, e.otherHosted.ID, "kurra-*", "user-other"); err != nil {
		t.Fatal(err)
	}

	rec := e.mustUploadNamed(t, target, "vfy-rich")
	var out struct {
		Warnings []struct {
			Kind, Relation, Capability, Message, Registry, Reservation string
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) != 2 {
		t.Fatalf("warnings = %+v, want provides vfy-virtual and obsoletes vfy-old", out.Warnings)
	}
	want := map[string]string{"vfy-virtual": "provides", "vfy-old": "obsoletes"}
	for _, w := range out.Warnings {
		if want[w.Capability] != w.Relation || w.Kind != "reserved_capability" || w.Registry != holder.Slug || w.Reservation != w.Capability {
			t.Errorf("warning = %+v", w)
		}
		delete(want, w.Capability)
	}
	if len(want) != 0 {
		t.Errorf("missing warnings for %v", want)
	}
	if msg := out.Warnings[0].Message; !strings.Contains(msg, "vfy-rich-2.5") || !strings.Contains(msg, "reservation") || !strings.Contains(msg, holder.Slug) {
		t.Errorf("message = %q", msg)
	}
	if got := e.auditEvents(audit.ActionHostedReservedCapability); len(got) != 2 || !strings.Contains(got[0].Detail, "operation=publish") {
		t.Fatalf("audit events = %+v", got)
	}
	// The package is stored and recorded under its own name only.
	if !e.hasPackage(t, target, "vfy-rich") || !e.everHostedHas(t, e.tenant, "vfy-rich") || e.everHostedHas(t, e.tenant, "vfy-virtual") {
		t.Fatal("the package was not stored, or a capability was recorded as a name")
	}
	// Mirrors still refuse files named for a reserved name.
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-virtual")), http.StatusForbidden)

	// Another tenant's reservation is reported without its details.
	rec = e.mustUploadNamed(t, target, "kurra-test")
	var cross struct {
		Warnings []map[string]any `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cross); err != nil {
		t.Fatal(err)
	}
	if len(cross.Warnings) != 1 || cross.Warnings[0]["registry"] != nil || cross.Warnings[0]["reservation"] != nil ||
		!strings.Contains(cross.Warnings[0]["message"].(string), "organization-wide reservation") {
		t.Fatalf("cross-tenant warnings = %+v", cross.Warnings)
	}

	// A package nothing of whose names is reserved elsewhere has no warnings.
	plain := e.newHosted(t, e.tenant, false)
	e.mustReserve(t, plain, "vfy-sup")
	rec = e.mustUploadNamed(t, plain, "vfy-sup")
	if strings.Contains(rec.Body.String(), "warnings") {
		t.Fatalf("a package without matches has warnings: %s", rec.Body.String())
	}
}

// Releasing a name from the ever-hosted record works under a lapsed license,
// like removal: it needs the versions purged (or a confirmation), and the
// tenant's mirrors serve the name again afterwards. While the license is
// lapsed, uploads are refused and the mirrors keep denying the name.
func TestEverHosted_ReleaseUnderALapsedLicense(t *testing.T) {
	e := newEnv(t)
	e.enableNamespace(t, "unrelated")
	reg := e.newHosted(t, e.tenant, false)
	e.mustUploadNamed(t, reg, "vfy-sup")
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusForbidden)

	e.ent.licensed.Store(false)
	rec := e.uploadNamed(t, reg, "kurra-test")
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Errorf("lapsed upload body = %s", rec.Body.String())
	}
	if e.hasPackage(t, reg, "kurra-test") || e.everHostedHas(t, e.tenant, "kurra-test") {
		t.Fatal("an unlicensed upload was stored or recorded")
	}
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusForbidden)

	release := "/ever-hosted?ecosystem=rpm&name=vfy-sup"
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenAdmin, nil), http.StatusConflict)
	e.mustAdmin(t, reg, http.StatusOK, "remove", tokenAdmin, sup)
	e.mustAdmin(t, reg, http.StatusOK, "purge", tokenAdmin, sup)
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenMember, nil), http.StatusForbidden)
	requireStatus(t, e.apiCall(http.MethodDelete, release, tokenAdmin, nil), http.StatusNoContent)
	if len(e.auditEvents(audit.ActionEverHostedRelease)) != 1 {
		t.Fatal("the release was not audited")
	}
	requireStatus(t, e.mirrorGet(mirrorFile("vfy-sup")), http.StatusOK)
}
