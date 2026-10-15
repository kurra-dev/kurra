package terraformhosted_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
)

func (e *env) everHostedHas(t *testing.T, name string) bool {
	t.Helper()
	ok, err := e.namespace.everHosted.Has(t.Context(), e.tenant, registries.Terraform, strings.ToLower(name))
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func (e *env) mustReserve(t *testing.T, regID, pattern string) {
	t.Helper()
	if rec := e.reserveOn(regID, pattern, nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve %q: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
	}
}

// release asks the administrator route to release a name from the ever-hosted
// record and returns the status.
func (e *env) release(name string, confirm bool) int {
	path := "/ever-hosted?ecosystem=terraform&name=" + name
	if confirm {
		path += "&confirm=true"
	}
	return e.apiCall(http.MethodDelete, path, tokenAdmin, nil).Code
}

func (e *env) setOverride(token, name string) *httptest.ResponseRecorder {
	return e.apiCall(http.MethodPut, "/shadow-overrides", token, map[string]string{"ecosystem": "terraform", "name": name})
}

// mirrorGet reads a path of the tenant's mirror registry.
func (e *env) mirrorGet(path string) *httptest.ResponseRecorder {
	return e.get(e.mirror, path, tokenOwner)
}

// removeAndPurge removes and purges a module version of a hosted registry
// through the admin API.
func (e *env) removeAndPurge(t *testing.T, regID, ns, name, system, version string) {
	t.Helper()
	body := adminBody{"namespace": ns, "name": name, "system": system, "version": version}
	for _, action := range []string{"remove", "purge"} {
		if rec := e.adminCallAt(e.adminPath(regID, "terraform-modules", action), tokenAdmin, body); rec.Code != http.StatusOK {
			t.Fatalf("%s %s/%s/%s@%s: %s", action, ns, name, system, version, describe(rec))
		}
	}
}

// adminErrorBody is the admin API's error envelope.
type adminErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) adminErrorBody {
	t.Helper()
	var body adminErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("not an error envelope: %s", rec.Body.String())
	}
	return body
}

// With strict mode on (the default of a hosted registry) an upload whose
// namespace no reservation of the registry covers is refused with 403 in the
// admin API's error shape, for modules and providers alike; a reservation is a
// whole namespace; with strict mode off everything is admitted.
func TestStrictMode_UploadNeedsACoveringReservation(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.setStrict(t, e.hosted.ID, true)

		rec := e.uploadModule(t, e.hosted.ID, "padlib", "vpc", "aws", "1.0.0", moduleArchive(t, "a"))
		requireStatus(t, rec, http.StatusForbidden)
		body := decodeError(t, rec)
		if body.Error.Code != "forbidden" {
			t.Errorf("error code = %q, want forbidden", body.Error.Code)
		}
		for _, want := range []string{`"padlib"`, "no reservation", "strict mode", string(rbac.PermissionRegistriesAdmin), "Nothing was uploaded"} {
			if !strings.Contains(body.Error.Message, want) {
				t.Errorf("message %q does not mention %q", body.Error.Message, want)
			}
		}
		rec = e.uploadProvider(t, e.hosted.ID, "padlib", newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		requireStatus(t, rec, http.StatusForbidden)
		if !strings.Contains(decodeError(t, rec).Error.Message, "no reservation") {
			t.Errorf("provider refusal: %s", rec.Body.String())
		}
		requireStatus(t, e.get(e.hosted, versionsPath("padlib", "vpc", "aws"), tokenOwner), http.StatusNotFound)
		if e.everHostedHas(t, "padlib/vpc/aws") || e.everHostedHas(t, "padlib/random") {
			t.Fatal("a refused upload left an ever-hosted record")
		}
		if !e.namespace.gov.has(audit.ActionHostedRefused, "outcome=refused", "status=403", "no reservation", `name="padlib/vpc/aws"`) {
			t.Fatalf("the refusal was not audited:\n%s", e.namespace.gov.describe())
		}

		// A reservation covers its namespace for modules and providers, in any
		// letter case.
		e.mustReserve(t, e.hosted.ID, "padlib")
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "padlib", "vpc", "aws", "1.0.0", moduleArchive(t, "a")), http.StatusCreated)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "PadLib", "net", "aws", "1.0.0", moduleArchive(t, "b")), http.StatusCreated)
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, "padlib", newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0"), http.StatusCreated)
		// A namespace is matched whole: a longer or shorter name is another one.
		for _, ns := range []string{"padlib2", "padli", "pad-lib", "other"} {
			if rec := e.uploadModule(t, e.hosted.ID, ns, "vpc", "aws", "1.0.0", moduleArchive(t, "c")); rec.Code != http.StatusForbidden {
				t.Fatalf("namespace %q is not covered by padlib: status = %d", ns, rec.Code)
			}
		}

		// Another registry's reservations admit nothing here.
		e.setStrict(t, e.second.ID, true)
		if rec := e.uploadModule(t, e.second.ID, "padlib", "vpc", "aws", "1.0.0", moduleArchive(t, "d")); rec.Code != http.StatusForbidden {
			t.Fatalf("another registry's reservation admitted an upload: %d", rec.Code)
		}

		// Strict mode off: unreserved namespaces upload.
		e.setStrict(t, e.hosted.ID, false)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "free", "all", "aws", "1.0.0", moduleArchive(t, "e")), http.StatusCreated)
	})
}

// A hosted upload is recorded in the ever-hosted record, but a Terraform
// address carries the registry's own host, so the record does not make the
// tenant's mirrors refuse the name: only a reservation does, for the whole
// namespace and for cached content as well.
func TestEverHosted_RecordedButOnlyReservationsDenyTheMirror(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		moduleVersions, providerVersions := versionsPath("acme", "vpc", "aws"), providerVersionsPath("acme", "random")

		// Before: the mirror relays both names.
		requireStatus(t, e.mirrorGet(moduleVersions), http.StatusOK)
		requireStatus(t, e.mirrorGet(providerVersions), http.StatusOK)

		e.mustUploadModule(t, "acme", "vpc", "aws", "1.0.0", moduleArchive(t, "a"))
		e.mustUploadProvider(t, "acme", newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		if !e.everHostedHas(t, "acme/vpc/aws") || !e.everHostedHas(t, "ACME/random") || e.everHostedHas(t, "acme/other/aws") {
			t.Fatal("the uploads are not in the ever-hosted record, or an upload that did not happen is")
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: registries.Terraform})
		if err != nil || len(page.Records) != 2 {
			t.Fatalf("ever-hosted records = %+v, %v; want the module and the provider", page.Records, err)
		}
		for _, rec := range page.Records {
			if rec.FirstRegistryID != e.hosted.ID {
				t.Errorf("record %q names registry %q, want the hosted registry", rec.Name, rec.FirstRegistryID)
			}
		}
		// Hosted names are not refused by the tenant's own mirror.
		before := e.upstreamHits.Load()
		requireStatus(t, e.mirrorGet(moduleVersions), http.StatusOK)
		requireStatus(t, e.mirrorGet(providerVersions), http.StatusOK)
		if e.upstreamHits.Load() == before {
			t.Fatal("the mirror did not ask its upstream for a name that is only ever-hosted")
		}
		requireStatus(t, e.get(e.hosted, moduleVersions, tokenOwner), http.StatusOK)

		// A reservation denies the namespace on the mirror without a request to
		// its upstream.
		e.mustReserve(t, e.hosted.ID, "acme")
		before = e.upstreamHits.Load()
		for _, path := range []string{moduleVersions, providerVersions, versionsPath("acme", "anything", "azure"), downloadPath("ACME", "vpc", "aws", "1.0.0")} {
			rec := e.mirrorGet(path)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reserved by a hosted registry") {
				t.Errorf("mirror %s: %s, want the reservation's 403", path, describe(rec))
			}
		}
		if e.upstreamHits.Load() != before {
			t.Fatal("denied requests reached the upstream")
		}
		// The hosted registry itself still serves it, and other namespaces are
		// relayed.
		requireStatus(t, e.get(e.hosted, moduleVersions, tokenOwner), http.StatusOK)
		requireStatus(t, e.mirrorGet(versionsPath("acmeextra", "vpc", "aws")), http.StatusOK)

		// Lifting the reservation lifts the denial.
		var list struct {
			Data []reservations.Reservation `json:"data"`
		}
		rec := e.apiCall(http.MethodGet, "/registries/"+e.hosted.ID+"/reservations", tokenAdmin, nil)
		requireStatus(t, rec, http.StatusOK)
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Data) != 1 {
			t.Fatalf("reservations = %s, %v", rec.Body.String(), err)
		}
		requireStatus(t, e.apiCall(http.MethodDelete, "/registries/"+e.hosted.ID+"/reservations/"+list.Data[0].ID, tokenAdmin, nil), http.StatusNoContent)
		requireStatus(t, e.mirrorGet(moduleVersions), http.StatusOK)
	})
}

// A failed or refused upload leaves no record, and a duplicate of a version
// that is already served still heals a record that failed.
func TestEverHosted_OnlyAReadyVersionIsRecorded(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)

		// A bad archive and a bad version are refused before anything is stored.
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "ghost", "bad", "aws", "1.0.0", []byte("not an archive")), http.StatusBadRequest)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "ghost", "bad", "aws", "latest", moduleArchive(t, "x")), http.StatusBadRequest)
		// So is a provider signed by a key the registry does not hold.
		stranger := newSigner(t, "stranger")
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, "ghost", newRelease(t, stranger, "bad", "1.0.0", "linux_amd64"), "5.0"), http.StatusBadRequest)

		// A storage failure releases the claim and records nothing.
		store := flaky(e)
		store.failPut.Store(true)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "ghost", "down", "aws", "1.0.0", moduleArchive(t, "x")), http.StatusInternalServerError)
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, "ghost", newRelease(t, s, "down", "1.0.0", "linux_amd64"), "5.0"), http.StatusInternalServerError)
		store.failPut.Store(false)

		for _, name := range []string{"ghost/bad/aws", "ghost/down/aws", "ghost/bad", "ghost/down"} {
			if e.everHostedHas(t, name) {
				t.Fatalf("%s is recorded although nothing was published", name)
			}
		}
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "ghost", "down", "aws", "1.0.0", moduleArchive(t, "x")), http.StatusCreated)
		if !e.everHostedHas(t, "ghost/down/aws") {
			t.Fatal("the retried upload was not recorded")
		}
	})
}

// Recording is retried; if it keeps failing the upload stands, the failure is
// audited, and a re-run of the same upload records the name.
func TestEverHosted_RecordingIsRetriedAndRepeatedByLaterUploads(t *testing.T) {
	defer terraformhosted.SetEverHostedRetry(3, time.Millisecond)()
	e := newEnv(t)
	n := e.enableNamespace(t)
	s := newSigner(t, "release")
	e.registerKey(t, e.hosted.ID, s)
	eh := n.fakeEverHosted

	eh.Fail = 2
	e.mustUploadModule(t, "flaky", "one", "aws", "1.0.0", moduleArchive(t, "a"))
	if !e.everHostedHas(t, "flaky/one/aws") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want recorded after 3", e.everHostedHas(t, "flaky/one/aws"), eh.Calls)
	}

	eh.Fail, eh.Calls = 10, 0
	e.mustUploadModule(t, "flaky", "two", "aws", "1.0.0", moduleArchive(t, "b"))
	if e.everHostedHas(t, "flaky/two/aws") || eh.Calls != 3 {
		t.Fatalf("recorded = %v after %d attempts, want 3 failed attempts", e.everHostedHas(t, "flaky/two/aws"), eh.Calls)
	}
	requireStatus(t, e.get(e.hosted, versionsPath("flaky", "two", "aws"), tokenOwner), http.StatusOK)
	if !n.gov.has(audit.ActionEverHostedRecordFailed, "unrecorded", `name="flaky/two/aws"`) {
		t.Fatalf("the failed recording was not audited:\n%s", n.gov.describe())
	}

	// A re-run is a duplicate (409), and it still records the name.
	eh.Fail = 0
	requireStatus(t, e.uploadModule(t, e.hosted.ID, "flaky", "two", "aws", "1.0.0", moduleArchive(t, "b")), http.StatusConflict)
	if !e.everHostedHas(t, "flaky/two/aws") {
		t.Fatal("the re-run did not record the module")
	}

	// The same for a provider.
	eh.Fail = 10
	r := newRelease(t, s, "random", "1.0.0", "linux_amd64")
	requireStatus(t, e.uploadProvider(t, e.hosted.ID, "flaky", r, "5.0"), http.StatusCreated)
	if e.everHostedHas(t, "flaky/random") {
		t.Fatal("the provider was recorded while the record was failing")
	}
	eh.Fail = 0
	requireStatus(t, e.uploadProvider(t, e.hosted.ID, "flaky", r, "5.0"), http.StatusConflict)
	if !e.everHostedHas(t, "flaky/random") {
		t.Fatal("the re-run did not record the provider")
	}
}

// Concurrent first uploads of one module record it once.
func TestEverHosted_ConcurrentFirstUploadsRecordOnce(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		const n = 8
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = e.uploadModule(t, e.hosted.ID, "racer", "pkg", "aws", fmt.Sprintf("1.0.%d", i), moduleArchive(t, fmt.Sprint(i))).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("uploader %d: status = %d", i, code)
			}
		}
		page, err := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{Ecosystem: registries.Terraform})
		if err != nil || len(page.Records) != 1 || page.Records[0].Name != "racer/pkg/aws" || page.Records[0].FirstRegistryID != e.hosted.ID {
			t.Fatalf("ever-hosted records = %+v, %v; want exactly racer/pkg/aws", page.Records, err)
		}
		if fake := e.namespace.fakeEverHosted; fake != nil && fake.Created != 1 {
			t.Fatalf("the fake created the record %d times", fake.Created)
		}
	})
}

// The same module in two hosted registries of one tenant: the record does not
// block the second registry and holds the name once. A reservation that would
// cover a namespace another hosted registry holds a module or a provider in is
// refused until that content is purged.
func TestCrossRegistry_SameNameAndReservations(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.second.ID, s)

		requireStatus(t, e.uploadModule(t, e.hosted.ID, "shared", "pkg", "aws", "1.0.0", moduleArchive(t, "a")), http.StatusCreated)
		requireStatus(t, e.uploadModule(t, e.second.ID, "shared", "pkg", "aws", "2.0.0", moduleArchive(t, "b")), http.StatusCreated)
		requireStatus(t, e.uploadProvider(t, e.second.ID, "gadgets", newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0"), http.StatusCreated)
		page, _ := e.namespace.everHosted.List(t.Context(), e.tenant, reservations.EverHostedFilter{})
		recorded := map[string]string{}
		for _, r := range page.Records {
			recorded[r.Name] = r.FirstRegistryID
		}
		if len(recorded) != 2 || recorded["shared/pkg/aws"] != e.hosted.ID || recorded["gadgets/random"] != e.second.ID {
			t.Fatalf("ever-hosted record = %v, want shared/pkg/aws (first registry hosted) and gadgets/random (second)", recorded)
		}

		// The first registry cannot reserve a namespace the second holds
		// content in, whatever the letter case.
		for _, pattern := range []string{"gadgets", "GADGETS"} {
			rec := e.reserveOn(e.hosted.ID, pattern, nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "gadgets/random") || !strings.Contains(rec.Body.String(), e.second.ID) {
				t.Fatalf("reserve %q: status = %d, body = %s", pattern, rec.Code, rec.Body.String())
			}
		}
		// The registry holding the content can reserve its own namespace, and
		// then nobody else can reserve it at all.
		e.mustReserve(t, e.second.ID, "gadgets")
		if rec := e.reserveOn(e.hosted.ID, "gadgets", nil); rec.Code != http.StatusConflict {
			t.Fatalf("a namespace reserved twice: %d", rec.Code)
		}
		// A namespace that only starts with the same letters covers nothing.
		e.mustReserve(t, e.hosted.ID, "gadget")

		// The same for a module: purging it frees the namespace.
		if rec := e.reserveOn(e.second.ID, "shared", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "shared/pkg/aws") {
			t.Fatalf("reserve shared on the second registry: %d %s", rec.Code, rec.Body.String())
		}
		e.removeAndPurge(t, e.hosted.ID, "shared", "pkg", "aws", "1.0.0")
		e.mustReserve(t, e.second.ID, "shared")
	})
}

// A Terraform address carries the registry's own host, so nothing is asked of
// the tenant's mirrors: a public namespace is uploaded without a conflict and
// without a request to any upstream. Reserving a namespace is allowed and
// answers with a warning that the tenant's mirrors will refuse it, which is
// audited; the exact-name override flag does not apply to a namespace.
func TestGuardrail_OnlyWarnsAndNeverAsksAMirror(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		before := e.upstreamHits.Load()
		requireStatus(t, e.uploadModule(t, e.hosted.ID, "hashicorp", "consul", "aws", "1.0.0", moduleArchive(t, "a")), http.StatusCreated)

		type result struct {
			Pattern  string                 `json:"pattern"`
			Warnings []reservations.Warning `json:"warnings"`
		}
		rec := e.reserveOn(e.hosted.ID, "hashicorp", nil)
		var res result
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &res) != nil || len(res.Warnings) != 1 ||
			res.Warnings[0].Kind != reservations.WarnPublicPrefix || res.Warnings[0].Name != "hashicorp" || !strings.Contains(res.Warnings[0].Message, "refused by this tenant's mirrors") {
			t.Fatalf("reserve hashicorp: %s", describe(rec))
		}
		if n := len(e.auditEvents(audit.ActionGuardrailPublicPrefix)); n != 1 {
			t.Fatalf("warnings audited = %d, want 1", n)
		}
		if e.upstreamHits.Load() != before {
			t.Fatal("a mirror's upstream was asked about a Terraform namespace")
		}
		if rec := e.reserveOn(e.hosted.ID, "other", map[string]any{"shadow_public_override": true}); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("override flag on a namespace: %d, want 422", rec.Code)
		}
		// A reservation that is not a namespace is refused.
		for _, pattern := range []string{"has/slash", "bad ns", "", "acme*"} {
			if rec := e.reserveOn(e.hosted.ID, pattern, nil); rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("reserve %q: %d, want 422", pattern, rec.Code)
			}
		}
	})
}

// The shadow override routes are shared by every ecosystem: only an
// administrator sets one, it is audited and listed, and removing it is audited
// too. Terraform uploads are never probed, so an override changes no upload.
func TestOverride_SetListRemoveAreAudited(t *testing.T) {
	namespaceCases(t, func(t *testing.T, e *env) {
		if rec := e.setOverride(tokenOwner, "acme/vpc/aws"); rec.Code != http.StatusForbidden {
			t.Fatalf("override as a publisher: %d, want 403", rec.Code)
		}
		rec := e.setOverride(tokenAdmin, "Acme/VPC/AWS")
		var o reservations.Override
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Name != "acme/vpc/aws" || o.OverrideBy == "" || o.OverrideAt.IsZero() {
			t.Fatalf("set override: %s", describe(rec))
		}
		events := e.auditEvents(audit.ActionShadowOverrideSet)
		if len(events) != 1 || !strings.Contains(events[0].Detail, `name="acme/vpc/aws"`) || !strings.Contains(events[0].Detail, "ecosystem=terraform") || events[0].Actor == "" {
			t.Fatalf("override audit = %+v", events)
		}
		list := e.apiCall(http.MethodGet, "/shadow-overrides?ecosystem=terraform", tokenAdmin, nil)
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"acme/vpc/aws"`) {
			t.Fatalf("list: %s", describe(list))
		}
		requireStatus(t, e.apiCall(http.MethodDelete, "/shadow-overrides?ecosystem=terraform&name=acme/vpc/aws", tokenAdmin, nil), http.StatusNoContent)
		requireStatus(t, e.apiCall(http.MethodDelete, "/shadow-overrides?ecosystem=terraform&name=acme/vpc/aws", tokenAdmin, nil), http.StatusNotFound)
		if len(e.auditEvents(audit.ActionShadowOverrideRemove)) != 1 {
			t.Fatal("the removal was not audited")
		}
	})
}
