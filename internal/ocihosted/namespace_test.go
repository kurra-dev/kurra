package ocihosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// flakyRecorder fails the first failures calls of RecordPublish, then passes
// them to the real recorder.
type flakyRecorder struct {
	inner ocihosted.EverHostedRecorder

	mu       sync.Mutex
	failures int
	calls    int
}

func (f *flakyRecorder) RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error) {
	f.mu.Lock()
	f.calls++
	fail := f.failures > 0
	if fail {
		f.failures--
	}
	f.mu.Unlock()
	if fail {
		return reservations.EverHosted{}, errors.New("ever-hosted store unavailable")
	}
	return f.inner.RecordPublish(ctx, tenantID, ecosystem, name, registryID)
}

func (f *flakyRecorder) failNext(n int) {
	f.mu.Lock()
	f.failures, f.calls = n, 0
	f.mu.Unlock()
}

func (f *flakyRecorder) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// api calls the admin API of the stack's tenant.
func (s *stack) api(method, path, token string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			s.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+s.tenantID+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.admin.ServeHTTP(rec, req)
	return rec
}

// reserve reserves a repository-name prefix on a registry as an administrator.
func (s *stack) reserve(regID, pattern string, extra map[string]any) *httptest.ResponseRecorder {
	s.t.Helper()
	body := map[string]any{"pattern": pattern}
	for k, v := range extra {
		body[k] = v
	}
	return s.api(http.MethodPost, "/registries/"+regID+"/reservations", "admin", body)
}

func (s *stack) mustReserve(regID, pattern string) {
	s.t.Helper()
	if rec := s.reserve(regID, pattern, nil); rec.Code != http.StatusCreated {
		s.t.Fatalf("reserve %q = %d %s", pattern, rec.Code, rec.Body)
	}
}

func (s *stack) everHostedHas(name string) bool {
	s.t.Helper()
	ok, err := s.everHosted.Has(context.Background(), s.tenantID, registries.Docker, name)
	if err != nil {
		s.t.Fatal(err)
	}
	return ok
}

func (s *stack) apiAudits(action string) []audit.Event {
	s.apiAudit.mu.Lock()
	defer s.apiAudit.mu.Unlock()
	var out []audit.Event
	for _, e := range s.apiAudit.events {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// ociErrors is the body the registry protocol answers errors with; docker
// prints its message after "error from registry:".
type ociErrors struct {
	Errors []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

func decodeOCIError(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var body ociErrors
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Errors) != 1 {
		t.Fatalf("body %q is not a one-error registry error: %v", rec.Body, err)
	}
	return body.Errors[0].Code, body.Errors[0].Message
}

func TestStrictModeRefusesARepositoryNoReservationCovers(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	img := newImage("v1")

	// With nothing reserved every push is refused, from the first request.
	rec := s.push(s.hostA, "member", "team/app", "v1", img)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("push with no reservation = %d %s", rec.Code, rec.Body)
	}
	code, msg := decodeOCIError(t, rec)
	if code != "DENIED" || !strings.Contains(msg, `"team/app"`) || !strings.Contains(msg, "strict mode") || !strings.Contains(msg, string(rbac.PermissionRegistriesAdmin)) || !strings.Contains(msg, "Nothing was pushed") {
		t.Fatalf("refusal = %s: %s", code, msg)
	}
	if n := s.bucket.Len(); n != 0 {
		t.Fatalf("a refused push wrote %d objects", n)
	}
	if s.everHostedHas("team/app") {
		t.Fatal("a refused push was recorded as hosted")
	}
	if actions := s.audit.actions(); len(actions) != 1 || actions[0] != audit.ActionHostedRefused {
		t.Fatalf("audit actions = %v, want one refused attempt", actions)
	}

	// Every write that names the repository is held to the reservations.
	for _, rec := range []*httptest.ResponseRecorder{
		s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/?digest="+sum(img.layer), "member", img.layer),
		s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/?mount="+sum(img.layer)+"&from=other", "member", nil),
		s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/v1", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest),
	} {
		if rec.Code != http.StatusForbidden {
			t.Fatalf("write to an unreserved repository = %d %s", rec.Code, rec.Body)
		}
	}

	// A reservation of a prefix opens the repositories below it, on path
	// segment boundaries.
	s.mustReserve(s.regA.ID, "team")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push below the reserved prefix = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/deep/er/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push deep below the reserved prefix = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push to the prefix itself = %d %s", rec.Code, rec.Body)
	}
	for _, repo := range []string{"team-two/app", "teams", "other/team"} {
		if rec := s.push(s.hostA, "member", repo, "v1", img); rec.Code != http.StatusForbidden {
			t.Fatalf("push to %s = %d %s, want 403 (the prefix covers whole path segments only)", repo, rec.Code, rec.Body)
		}
	}

	// A name the registry protocol rejects is answered as that, not as a
	// reservation problem.
	rec = s.do(s.hostA, http.MethodPost, "/v2/Team/App/blobs/uploads/", "member", nil)
	if code, _ := decodeOCIError(t, rec); rec.Code != http.StatusBadRequest || code != "NAME_INVALID" {
		t.Fatalf("push to an invalid name = %d %s", rec.Code, rec.Body)
	}

	// Reads and removals are never held to reservations.
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "readonly", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull = %d", rec.Code)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/other/app/manifests/v1", "readonly", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("pull of an unreserved, unknown repository = %d, want 404", rec.Code)
	}
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/"+sum(img.manifest), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}

	// Another registry of the tenant keeps its own settings and reservations.
	if rec := s.push(s.hostB, "member", "anything/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push to the registry that is not strict = %d %s", rec.Code, rec.Body)
	}
}

func TestStrictModeOffAcceptsAnyRepository(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	if rec := s.push(s.hostA, "member", "free/app", "v1", newImage("v1")); rec.Code != http.StatusForbidden {
		t.Fatalf("strict push = %d", rec.Code)
	}
	s.setStrict(&s.regA, false)
	if rec := s.push(s.hostA, "member", "free/app", "v1", newImage("v1")); rec.Code != http.StatusCreated {
		t.Fatalf("push with strict mode off = %d %s", rec.Code, rec.Body)
	}
	// Turning it back on holds later pushes, not what is there.
	s.setStrict(&s.regA, true)
	if rec := s.push(s.hostA, "member", "free/app", "v2", newImage("v2")); rec.Code != http.StatusForbidden {
		t.Fatalf("push after strict mode came back on = %d", rec.Code)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/free/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull of what was pushed before = %d", rec.Code)
	}
}

func TestReservationLiftedMidPushRefusesTheNextRequest(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "team")
	img := newImage("v1")

	start := s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/", "member", nil)
	if start.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", start.Code, start.Body)
	}
	list := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "admin", nil)
	var got struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		StrictMode bool `json:"strict_mode"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || len(got.Data) != 1 || !got.StrictMode {
		t.Fatalf("reservations = %d %s", list.Code, list.Body)
	}
	if rec := s.api(http.MethodDelete, "/registries/"+s.regA.ID+"/reservations/"+got.Data[0].ID, "admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove reservation = %d %s", rec.Code, rec.Body)
	}
	loc := start.Header().Get("Location")
	if rec := s.do(s.hostA, http.MethodPut, loc+"?digest="+sum(img.layer), "member", img.layer); rec.Code != http.StatusForbidden {
		t.Fatalf("finishing an upload whose reservation was lifted = %d %s", rec.Code, rec.Body)
	}
}

func TestPushRecordsTheRepositoryAfterTheManifestIsStored(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "team")
	img := newImage("v1")

	// Blobs alone, and a manifest that is refused, leave nothing recorded.
	for _, blob := range [][]byte{img.layer, img.config} {
		if rec := s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/?digest="+sum(blob), "member", blob); rec.Code != http.StatusCreated {
			t.Fatalf("blob = %d %s", rec.Code, rec.Body)
		}
	}
	if s.everHostedHas("team/app") {
		t.Fatal("a blob upload was recorded as hosted")
	}
	broken := newImage("v2")
	if rec := s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/v2", "member", broken.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusBadRequest {
		t.Fatalf("manifest with unknown blobs = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("team/app") {
		t.Fatal("a refused manifest was recorded as hosted")
	}

	if rec := s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/v1", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	if !s.everHostedHas("team/app") {
		t.Fatal("the pushed repository is not in the ever-hosted record")
	}
	// Only the repository is recorded, once, and a second push changes nothing.
	if rec := s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/v1-again", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("second tag = %d", rec.Code)
	}
	page, err := s.everHosted.List(context.Background(), s.tenantID, reservations.EverHostedFilter{Ecosystem: registries.Docker, Limit: 10})
	if err != nil || len(page.Records) != 1 || page.Records[0].Name != "team/app" || page.Records[0].FirstRegistryID != s.regA.ID {
		t.Fatalf("ever-hosted records = %+v, %v", page.Records, err)
	}
}

func TestEverHostedRecordingIsRetriedAndHealedAndAudited(t *testing.T) {
	restore := ocihosted.SetEverHostedRetry(3, time.Millisecond)
	defer restore()
	s := newStack(t)
	img := newImage("v1")

	// A store that recovers within the retries records the name.
	s.recorder.failNext(2)
	if rec := s.push(s.hostA, "member", "heal/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if c := s.recorder.callCount(); c != 3 || !s.everHostedHas("heal/app") {
		t.Fatalf("recorder calls = %d, recorded = %v; want 3 and true", c, s.everHostedHas("heal/app"))
	}

	// One that stays down does not undo the push: it is audited, and the next
	// push of the repository records it.
	s.recorder.failNext(3)
	if rec := s.push(s.hostA, "member", "down/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push with the record down = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("down/app") {
		t.Fatal("the name was recorded although the store failed every attempt")
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/down/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("the pushed image is not served = %d", rec.Code)
	}
	var failed []string
	for _, a := range s.audit.actions() {
		if a == audit.ActionEverHostedRecordFailed {
			failed = append(failed, a)
		}
	}
	if len(failed) != 1 {
		t.Fatalf("audit actions = %v, want one %s", s.audit.actions(), audit.ActionEverHostedRecordFailed)
	}
	if rec := s.do(s.hostA, http.MethodPut, "/v2/down/app/manifests/v2", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("second tag = %d", rec.Code)
	}
	if !s.everHostedHas("down/app") {
		t.Fatal("a later push did not record the repository")
	}
}

func TestMirrorsRefuseOnlyReservedRepositories(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	if rec := s.push(s.hostA, "member", "published/app", "v1", newImage("v1")); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	denied := func(name string) bool {
		t.Helper()
		d, err := s.denier.MirrorDenied(ctx, s.tenantID, registries.Docker, name, registries.AddressingHostname)
		if err != nil {
			t.Fatal(err)
		}
		return d.Denied
	}
	// An image reference carries its registry's host, so being hosted does not
	// make a mirror refuse the name.
	if !s.everHostedHas("published/app") || denied("published/app") {
		t.Fatalf("recorded = %v, denied = %v; want the name recorded and not denied", s.everHostedHas("published/app"), denied("published/app"))
	}
	// A reservation does, below the prefix only.
	s.mustReserve(s.regA.ID, "published")
	if !denied("published/app") || !denied("published/other/app") || !denied("published") {
		t.Fatal("a mirror still serves a reserved repository")
	}
	if denied("publishedx/app") || denied("library/published") {
		t.Fatal("a mirror refuses a repository the reservation does not cover")
	}
}

func TestReservationsAreUniqueAcrossRegistries(t *testing.T) {
	s := newStack(t)
	s.mustReserve(s.regA.ID, "team")
	for _, pattern := range []string{"team", "team/sub", "TEAM"} {
		rec := s.reserve(s.regB.ID, pattern, nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "overlaps") {
			t.Fatalf("reserve %q on the other registry = %d %s, want an overlap conflict", pattern, rec.Code, rec.Body)
		}
	}
	// A prefix that shares only characters, not a path segment, does not overlap.
	if rec := s.reserve(s.regB.ID, "team-two", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve team-two = %d %s", rec.Code, rec.Body)
	}
	// A prefix above an existing reservation overlaps it as well.
	if rec := s.reserve(s.regB.ID, "team-two/x", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reserve below team-two = %d", rec.Code)
	}
}

func TestReservationCannotCoverARepositoryAnotherRegistryHolds(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostB, "member", "shared/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	rec := s.reserve(s.regA.ID, "shared", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "shared/app") || !strings.Contains(rec.Body.String(), s.regB.ID) {
		t.Fatalf("reserve over another registry's repository = %d %s", rec.Code, rec.Body)
	}
	// Removed but not purged still holds the name.
	md := sum(img.manifest)
	if rec := s.adminDoIn("admin", s.tenantID, "remove", s.regB.ID, map[string]string{"repository": "shared/app", "reference": md}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "shared", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reserve over a removed repository = %d, want 409", rec.Code)
	}
	// Once every manifest is purged the repository holds nothing.
	if rec := s.adminDoIn("admin", s.tenantID, "purge", s.regB.ID, map[string]string{"repository": "shared/app", "digest": md}); rec.Code != http.StatusOK {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "shared", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve after the purge = %d %s", rec.Code, rec.Body)
	}
	// The registry's own repositories are not in the way of its own reservation.
	if rec := s.push(s.hostA, "member", "mine/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "mine", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve over the registry's own repository = %d %s", rec.Code, rec.Body)
	}
}

func TestReservingAPublicNamespaceWarnsAndAsksNoMirror(t *testing.T) {
	s := newStack(t)
	rec := s.reserve(s.regA.ID, "library", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("reserve = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Warnings []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Warnings) != 1 || got.Warnings[0].Kind != "public_prefix" || got.Warnings[0].Name != "library" {
		t.Fatalf("warnings = %s (%v)", rec.Body, err)
	}
	if n := len(s.apiAudits(audit.ActionGuardrailPublicPrefix)); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionGuardrailPublicPrefix)
	}
	if n := len(s.apiAudits(audit.ActionReservationAdd)); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionReservationAdd)
	}
	// A repository name is a path prefix, so the override of an exact public
	// name has nothing to apply to.
	if rec := s.reserve(s.regA.ID, "official", map[string]any{"shadow_public_override": true}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("override on a prefix = %d %s", rec.Code, rec.Body)
	}
	// Patterns that are not repository-name prefixes are refused.
	for _, pattern := range []string{"Team Name", "team//app", "/team", "team/", "a*"} {
		if rec := s.reserve(s.regA.ID, pattern, nil); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("reserve %q = %d %s, want 422", pattern, rec.Code, rec.Body)
		}
	}
}

func TestReservationsNeedTheLicenseButRemovalAndPushDeniedDoNot(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "team")
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	s.license.set(false)
	if rec := s.reserve(s.regA.ID, "other", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "license") {
		t.Fatalf("reserve without a license = %d %s", rec.Code, rec.Body)
	}
	// Without a license the push is refused for the license, before the
	// reservations are looked at, and reads go on.
	rec := s.push(s.hostA, "member", "other/app", "v1", img)
	if _, msg := decodeOCIError(t, rec); rec.Code != http.StatusForbidden || !strings.Contains(msg, "not licensed") {
		t.Fatalf("push without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull without a license = %d", rec.Code)
	}
	// A reservation can be lifted, and the name released, whatever the license.
	list := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "admin", nil)
	var got struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || len(got.Data) != 1 {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	if rec := s.api(http.MethodDelete, "/registries/"+s.regA.ID+"/reservations/"+got.Data[0].ID, "admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove reservation without a license = %d %s", rec.Code, rec.Body)
	}
}

func TestReleasingAHostedRepositoryNeedsItsManifestsPurged(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	release := func(confirm bool) *httptest.ResponseRecorder {
		path := "/ever-hosted?ecosystem=docker&name=team/app"
		if confirm {
			path += "&confirm=true"
		}
		return s.api(http.MethodDelete, path, "admin", nil)
	}
	if rec := release(false); rec.Code != http.StatusConflict {
		t.Fatalf("release of a repository that still has images = %d %s", rec.Code, rec.Body)
	}
	md := sum(img.manifest)
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": md}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := release(false); rec.Code != http.StatusConflict {
		t.Fatalf("release of a repository whose image is only removed = %d", rec.Code)
	}
	if rec := s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusOK {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}

	// Release works under a lapsed license, like removal.
	s.license.set(false)
	if rec := release(false); rec.Code != http.StatusNoContent {
		t.Fatalf("release after the purge = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("team/app") {
		t.Fatal("the name is still recorded after its release")
	}
	if n := len(s.apiAudits(audit.ActionEverHostedRelease)); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionEverHostedRelease)
	}

	// With confirm an administrator releases a name whose images remain.
	s.license.set(true)
	if rec := s.push(s.hostA, "member", "team/app", "v9", newImage("v9")); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := release(true); rec.Code != http.StatusNoContent {
		t.Fatalf("confirmed release = %d %s", rec.Code, rec.Body)
	}
}

func TestNamespaceAdminRoutesNeedThePermissionAndTheTenant(t *testing.T) {
	s := newStack(t)
	s.mustReserve(s.regA.ID, "team")

	for _, token := range []string{"member", "readonly"} {
		rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/reservations", token, map[string]string{"pattern": "x" + token})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("reserve as %s = %d %s, want 403", token, rec.Code, rec.Body)
		}
		if rec := s.api(http.MethodGet, "/ever-hosted", token, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("list ever-hosted as %s = %d, want 403", token, rec.Code)
		}
	}
	// An administrator of another tenant sees and changes nothing here.
	rec := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "otheradmin", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("list as another tenant's administrator = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/reservations", "otheradmin", map[string]string{"pattern": "evil"}); rec.Code != http.StatusForbidden {
		t.Fatalf("reserve as another tenant's administrator = %d", rec.Code)
	}
	list := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "admin", nil)
	if strings.Contains(list.Body.String(), "evil") {
		t.Fatalf("another tenant's reservation was recorded: %s", list.Body)
	}
}
