package helmhosted_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocihosted"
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

// reserve reserves a chart-name prefix on a registry as an administrator.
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
	ok, err := s.everHosted.Has(context.Background(), s.tenantID, registries.Helm, name)
	if err != nil {
		s.t.Fatal(err)
	}
	return ok
}

func (s *stack) apiAudits(action string) int {
	return s.apiAudit.count(action)
}

// startUpload opens an upload session, as the first request of a blob push.
func (s *stack) startUpload(host, token, repo string) *httptest.ResponseRecorder {
	return s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/", token, nil)
}

func TestStrictModeRefusesEveryWriteToAnUnreservedChartName(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	c := newChart(t, "acme-web", "1.0.0", "a")
	host := s.regA.Hostname

	// The first request of a push already gets the answer, wherever the chart
	// goes in the repository path.
	for _, repo := range []string{"acme-web", "charts/acme-web"} {
		wantOCIError(t, s.startUpload(host, "member", repo), http.StatusForbidden, "DENIED", "strict mode")
		wantOCIError(t, s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/?digest="+sum(c.config), "member", c.config), http.StatusForbidden, "DENIED", "strict mode")
		wantOCIError(t, s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/?mount="+sum(c.config)+"&from=other", "member", nil), http.StatusForbidden, "DENIED", "strict mode")
		m := c.manifest(created1)
		wantOCIError(t, s.do(host, http.MethodPut, "/v2/"+repo+"/manifests/1.0.0", "member", m, "Content-Type", "application/vnd.oci.image.manifest.v1+json"), http.StatusForbidden, "DENIED", "strict mode")
	}
	rec := s.push(host, "member", "charts/acme-web", c, created1)
	wantOCIError(t, rec, http.StatusForbidden, "DENIED", "strict mode")
	_, msg := decodeOCIError(t, rec)
	for _, want := range []string{`"acme-web"`, "chart", string(rbac.PermissionRegistriesAdmin), "Nothing was pushed"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("refusal %q does not mention %q", msg, want)
		}
	}
	if rec := s.chartMuseumUpload(s.regA, "member", c.archive, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "strict mode") {
		t.Fatalf("classic upload = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminUpload(s.regA, "admin", c.archive, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "strict mode") {
		t.Fatalf("admin upload = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("acme-web") {
		t.Fatal("a refused push was recorded as hosted")
	}
	// The refusals are audited as changing nothing.
	if n := s.audit.count(audit.ActionHostedRefused); n == 0 {
		t.Fatalf("audit actions = %v, want refused writes", s.audit.actions())
	}

	// A name the protocol rejects stays that error, and reads are not held to
	// strict mode.
	if rec := s.startUpload(host, "member", "charts/Acme_Web"); rec.Code == http.StatusForbidden {
		t.Fatalf("an invalid repository name is answered as a reservation refusal: %s", rec.Body)
	}
	if rec := s.do(host, http.MethodGet, "/v2/charts/acme-web/tags/list", "member", nil); rec.Code == http.StatusForbidden {
		t.Fatalf("a read was held to strict mode: %d %s", rec.Code, rec.Body)
	}
}

func TestStrictModeOffAcceptsAnyChartName(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, false)
	if rec := s.push(s.regA.Hostname, "member", "anything/goes", newChart(t, "goes", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "other", "1.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	// Turning it back on holds the next publish only.
	s.setStrict(&s.regA, true)
	wantOCIError(t, s.push(s.regA.Hostname, "member", "third", newChart(t, "third", "1.0.0", "a"), created1), http.StatusForbidden, "DENIED", "strict mode")
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/anything/goes/manifests/1.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull of a chart pushed before strict mode = %d", rec.Code)
	}
}

func TestAReservationIsALiteralPrefixOfTheChartName(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "acme")
	host := s.regA.Hostname

	// No boundary: the prefix covers a name that merely starts with it, under
	// any repository path, and compares in lowercase.
	for _, tc := range []struct{ repo, name string }{
		{"acme", "acme"}, {"acme-web", "acme-web"}, {"acmeweb", "acmeweb"}, {"team/acme-db", "acme-db"}, {"a/b/acme.cache", "acme.cache"},
	} {
		if rec := s.push(host, "member", tc.repo, newChart(t, tc.name, "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
			t.Fatalf("push of %s = %d %s", tc.repo, rec.Code, rec.Body)
		}
	}
	// The path is not what is matched: a reserved word in the path does not
	// cover a chart whose name does not start with the prefix.
	wantOCIError(t, s.push(host, "member", "acme/web", newChart(t, "web", "1.0.0", "a"), created1), http.StatusForbidden, "DENIED", "strict mode")
	wantOCIError(t, s.push(host, "member", "my-acme", newChart(t, "my-acme", "1.0.0", "a"), created1), http.StatusForbidden, "DENIED", "strict mode")

	// Patterns that are not chart-name prefixes are refused, and a trailing
	// star is the same prefix.
	for _, pattern := range []string{"Acme Web", "acme/web", "-acme", "*", "a*b", ""} {
		if rec := s.reserve(s.regA.ID, pattern, nil); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("reserve %q = %d %s, want 422", pattern, rec.Code, rec.Body)
		}
	}
	if rec := s.reserve(s.regA.ID, "Beta*", nil); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"beta"`) {
		t.Fatalf("reserve Beta* = %d %s, want the prefix beta", rec.Code, rec.Body)
	}
}

func TestReservationLiftedMidPushRefusesTheNextRequest(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "acme")
	host := s.regA.Hostname
	c := newChart(t, "acme-web", "1.0.0", "a")

	start := s.startUpload(host, "member", "charts/acme-web")
	if start.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", start.Code, start.Body)
	}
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
		t.Fatalf("lift = %d %s", rec.Code, rec.Body)
	}
	loc := start.Header().Get("Location")
	sep := "?"
	if strings.Contains(loc, "?") {
		sep = "&"
	}
	wantOCIError(t, s.do(host, http.MethodPut, loc+sep+"digest="+sum(c.config), "member", c.config), http.StatusForbidden, "DENIED", "strict mode")
}

func TestPublishRecordsTheChartNameAfterItIsStored(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "acme")
	c := newChart(t, "acme-web", "1.0.0", "a")
	host := s.regA.Hostname

	// Blobs alone and a refused manifest leave nothing recorded.
	for _, blob := range [][]byte{c.config, c.archive} {
		if rec := s.do(host, http.MethodPost, "/v2/charts/acme-web/blobs/uploads/?digest="+sum(blob), "member", blob); rec.Code != http.StatusCreated {
			t.Fatalf("blob = %d %s", rec.Code, rec.Body)
		}
	}
	if s.everHostedHas("acme-web") {
		t.Fatal("a blob upload was recorded as hosted")
	}
	if rec := s.push(host, "member", "charts/other-web", newChart(t, "acme-web", "1.0.0", "a"), created1); rec.Code == http.StatusCreated {
		t.Fatal("a chart pushed under another name was accepted")
	}
	if s.everHostedHas("acme-web") || s.everHostedHas("other-web") {
		t.Fatal("a refused manifest was recorded as hosted")
	}

	if rec := s.push(host, "member", "charts/acme-web", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	// The chart name is recorded, not the repository path, once, whichever way
	// the chart was published.
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "acme-db", "1.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(host, "member", "charts/acme-web", c, created2); rec.Code != http.StatusCreated {
		t.Fatalf("second push = %d %s", rec.Code, rec.Body)
	}
	page, err := s.everHosted.List(context.Background(), s.tenantID, reservations.EverHostedFilter{Ecosystem: registries.Helm, Limit: 10})
	if err != nil || len(page.Records) != 2 {
		t.Fatalf("ever-hosted records = %+v, %v", page.Records, err)
	}
	names := map[string]string{}
	for _, r := range page.Records {
		names[r.Name] = r.FirstRegistryID
	}
	if names["acme-web"] != s.regA.ID || names["acme-db"] != s.regA.ID {
		t.Fatalf("recorded names = %v", names)
	}
}

func TestEverHostedRecordingIsRetriedAndHealedAndAudited(t *testing.T) {
	s := newStack(t)
	host := s.regA.Hostname

	// A store that recovers within the retries records the name.
	s.recorder.failNext(2)
	if rec := s.push(host, "member", "heal", newChart(t, "heal", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if c := s.recorder.callCount(); !s.everHostedHas("heal") || c < 3 {
		t.Fatalf("recorder calls = %d, recorded = %v; want the name recorded after retries", c, s.everHostedHas("heal"))
	}

	// One that stays down does not undo the publish: it is audited, and the
	// next publish of the chart records it.
	s.recorder.failNext(100)
	down := newChart(t, "down", "1.0.0", "a")
	if rec := s.push(host, "member", "down", down, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push with the record down = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("down") {
		t.Fatal("the name was recorded although the store failed every attempt")
	}
	if rec := s.do(host, http.MethodGet, "/v2/down/manifests/1.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("the pushed chart is not served = %d", rec.Code)
	}
	if n := s.audit.count(audit.ActionEverHostedRecordFailed); n == 0 {
		t.Fatalf("audit actions = %v, want %s", s.audit.actions(), audit.ActionEverHostedRecordFailed)
	}
	s.recorder.failNext(0)
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "down", "1.1.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("second version = %d %s", rec.Code, rec.Body)
	}
	if !s.everHostedHas("down") {
		t.Fatal("a later publish did not record the chart name")
	}
}

func TestOnlyReservationsMakeMirrorsRefuseAChartName(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	if rec := s.push(s.regA.Hostname, "member", "published", newChart(t, "published", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	denied := func(name string, addressing registries.Addressing) bool {
		t.Helper()
		d, err := s.denier.MirrorDenied(ctx, s.tenantID, registries.Helm, name, addressing)
		if err != nil {
			t.Fatal(err)
		}
		return d.Denied
	}
	// A chart reference carries its repository, so being hosted does not make
	// a classic or an OCI mirror refuse the name.
	if !s.everHostedHas("published") {
		t.Fatal("the published chart is not in the ever-hosted record")
	}
	for _, addressing := range []registries.Addressing{registries.AddressingPath, registries.AddressingHostname} {
		if denied("published", addressing) {
			t.Fatalf("a %s-addressed mirror refuses a chart that is only hosted", addressing)
		}
	}
	// A reservation does, for both, by prefix.
	s.mustReserve(s.regA.ID, "publish")
	for _, addressing := range []registries.Addressing{registries.AddressingPath, registries.AddressingHostname} {
		if !denied("published", addressing) || !denied("publish", addressing) {
			t.Fatalf("a %s-addressed mirror still serves a reserved chart", addressing)
		}
		if denied("unpublished", addressing) || denied("pub", addressing) {
			t.Fatalf("a %s-addressed mirror refuses a chart the reservation does not cover", addressing)
		}
	}
}

func TestReservationsAreUniqueAcrossRegistriesAsPrefixes(t *testing.T) {
	s := newStack(t)
	s.mustReserve(s.regA.ID, "acme")
	// A prefix overlaps when either covers the other, with no boundary.
	for _, pattern := range []string{"acme", "acme-web", "ac", "ACME"} {
		rec := s.reserve(s.regB.ID, pattern, nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "overlaps") {
			t.Fatalf("reserve %q on the other registry = %d %s, want an overlap conflict", pattern, rec.Code, rec.Body)
		}
	}
	if rec := s.reserve(s.regB.ID, "beta", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve beta = %d %s", rec.Code, rec.Body)
	}
}

func TestReservationCannotCoverAChartAnotherRegistryHolds(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "shared-app", "1.0.0", "a")
	if rec := s.push(s.regB.Hostname, "member", "shared-app", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	rec := s.reserve(s.regA.ID, "shared", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "shared-app") || !strings.Contains(rec.Body.String(), s.regB.ID) {
		t.Fatalf("reserve over another registry's chart = %d %s", rec.Code, rec.Body)
	}
	// Removed but not purged still holds the name.
	path := "/registries/" + s.regB.ID + "/helm-charts"
	body := map[string]any{"name": "shared-app", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "shared", nil); rec.Code != http.StatusConflict {
		t.Fatalf("reserve over a removed chart = %d, want 409", rec.Code)
	}
	// Once every version is purged the chart holds nothing.
	if rec := s.api(http.MethodPost, path+"/purge", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "shared", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve after the purge = %d %s", rec.Code, rec.Body)
	}
	// The registry's own charts are not in the way of its own reservation.
	if rec := s.push(s.regA.Hostname, "member", "mine-app", newChart(t, "mine-app", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.reserve(s.regA.ID, "mine", nil); rec.Code != http.StatusCreated {
		t.Fatalf("reserve over the registry's own chart = %d %s", rec.Code, rec.Body)
	}
}

func TestReservingAPublicChartNameOnlyWarnsAndAsksNoMirror(t *testing.T) {
	s := newStack(t)
	rec := s.reserve(s.regA.ID, "nginx", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("reserve = %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Warnings []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Warnings) != 1 || got.Warnings[0].Kind != "public_prefix" || got.Warnings[0].Name != "nginx" {
		t.Fatalf("warnings = %s (%v)", rec.Body, err)
	}
	if n := s.apiAudits(audit.ActionGuardrailPublicPrefix); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionGuardrailPublicPrefix)
	}
	if n := s.apiAudits(audit.ActionReservationAdd); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionReservationAdd)
	}
	// Publishing a name that exists elsewhere is never refused for that: there
	// is no probe, so there is no verdict and no override to ask for.
	s.setStrict(&s.regA, true)
	if rec := s.push(s.regA.Hostname, "member", "nginx", newChart(t, "nginx", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push of a reserved public name = %d %s", rec.Code, rec.Body)
	}
	if n := s.apiAudits(audit.ActionGuardrailPublicName) + s.apiAudits(audit.ActionGuardrailProbeUnavailable); n != 0 {
		t.Fatalf("%d name-level guardrail events, want none", n)
	}
	// The exact-name override has nothing to apply to a prefix.
	if rec := s.reserve(s.regA.ID, "redis", map[string]any{"shadow_public_override": true}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("override on a prefix = %d %s", rec.Code, rec.Body)
	}
}

func TestReservationsNeedTheLicenseButRemovalAndLiftingDoNot(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	s.mustReserve(s.regA.ID, "acme")
	c := newChart(t, "acme-web", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "acme-web", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	s.license.set(false)
	if rec := s.reserve(s.regA.ID, "other", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "license") {
		t.Fatalf("reserve without a license = %d %s", rec.Code, rec.Body)
	}
	// Without a license the publish is refused for the license, before the
	// reservations are looked at, and reads go on.
	rec := s.push(s.regA.Hostname, "member", "other-web", newChart(t, "other-web", "1.0.0", "a"), created1)
	if _, msg := decodeOCIError(t, rec); rec.Code != http.StatusForbidden || !strings.Contains(msg, "not licensed") {
		t.Fatalf("push without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/acme-web/manifests/1.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull without a license = %d", rec.Code)
	}
	// A reservation can be lifted whatever the license.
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
		t.Fatalf("lift without a license = %d %s", rec.Code, rec.Body)
	}
}

func TestReleasingAChartNameNeedsItsVersionsPurged(t *testing.T) {
	s := newStack(t)
	if rec := s.push(s.regA.Hostname, "member", "team/mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	release := func(confirm bool) *httptest.ResponseRecorder {
		path := "/ever-hosted?ecosystem=helm&name=mychart"
		if confirm {
			path += "&confirm=true"
		}
		return s.api(http.MethodDelete, path, "admin", nil)
	}
	if rec := release(false); rec.Code != http.StatusConflict {
		t.Fatalf("release of a chart that still has versions = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := release(false); rec.Code != http.StatusConflict {
		t.Fatalf("release of a chart whose version is only removed = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/purge", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}

	// Release works under a lapsed license, like removal.
	s.license.set(false)
	if rec := release(false); rec.Code != http.StatusNoContent {
		t.Fatalf("release after the purge = %d %s", rec.Code, rec.Body)
	}
	if s.everHostedHas("mychart") {
		t.Fatal("the name is still recorded after its release")
	}
	if n := s.apiAudits(audit.ActionEverHostedRelease); n != 1 {
		t.Fatalf("%d %s events, want 1", n, audit.ActionEverHostedRelease)
	}

	// With confirm an administrator releases a name whose versions remain.
	s.license.set(true)
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "mychart", "2.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if rec := release(true); rec.Code != http.StatusNoContent {
		t.Fatalf("confirmed release = %d %s", rec.Code, rec.Body)
	}
}

func TestNamespaceAdminRoutesNeedThePermissionAndTheTenant(t *testing.T) {
	s := newStack(t)
	s.mustReserve(s.regA.ID, "acme")

	for _, token := range []string{"member", "readonly", "helmpush"} {
		rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/reservations", token, map[string]string{"pattern": "x" + token})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("reserve as %s = %d %s, want 403", token, rec.Code, rec.Body)
		}
		if rec := s.api(http.MethodGet, "/ever-hosted", token, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("list ever-hosted as %s = %d, want 403", token, rec.Code)
		}
	}
	// An administrator of another tenant sees and changes nothing here.
	if rec := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "stranger", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("list as another tenant's administrator = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/reservations", "stranger", map[string]string{"pattern": "evil"}); rec.Code != http.StatusForbidden {
		t.Fatalf("reserve as another tenant's administrator = %d", rec.Code)
	}
	if rec := s.api(http.MethodDelete, "/ever-hosted?ecosystem=helm&name=acme-web&confirm=true", "stranger", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("release as another tenant's administrator = %d", rec.Code)
	}
	list := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/reservations", "admin", nil)
	if strings.Contains(list.Body.String(), "evil") {
		t.Fatalf("another tenant's reservation was recorded: %s", list.Body)
	}
}
