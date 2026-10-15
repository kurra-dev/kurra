package helmhosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

const created1, created2 = "2026-01-01T00:00:00Z", "2026-02-02T00:00:00Z"

func TestPushedChartIsPulledAndListedByTheClassicIndex(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")

	if rec := s.push(s.regA.Hostname, "member", "charts/mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	// helm pull oci://: the manifest by tag and the chart blob.
	rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/charts/mychart/manifests/1.0.0", "member", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.manifest(created1)) {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/charts/mychart/blobs/"+sum(c.archive), "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.archive) {
		t.Fatalf("chart blob = %d", rec.Code)
	}

	// helm repo add and helm repo update: the same chart in the index, over
	// HTTP Basic, with a digest of the chart bytes and a URL below the repository.
	rec = s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("index = %d %s", rec.Code, rec.Body)
	}
	var idx struct {
		APIVersion string `yaml:"apiVersion"`
		Entries    map[string][]struct {
			Name        string   `yaml:"name"`
			Version     string   `yaml:"version"`
			Digest      string   `yaml:"digest"`
			Created     string   `yaml:"created"`
			URLs        []string `yaml:"urls"`
			Description string   `yaml:"description"`
			Keywords    []string `yaml:"keywords"`
		} `yaml:"entries"`
	}
	if err := yaml.Unmarshal(rec.Body.Bytes(), &idx); err != nil {
		t.Fatal(err)
	}
	entries := idx.Entries["mychart"]
	if idx.APIVersion != "v1" || len(entries) != 1 {
		t.Fatalf("index = %s", rec.Body)
	}
	e := entries[0]
	if e.Name != "mychart" || e.Version != "1.0.0" || e.Digest != strings.TrimPrefix(sum(c.archive), "sha256:") ||
		len(e.URLs) != 1 || e.URLs[0] != "charts/mychart/mychart-1.0.0.tgz" || e.Created == "" || e.Description != "a test chart" || len(e.Keywords) != 1 {
		t.Fatalf("entry = %+v", e)
	}

	// helm install repo/chart: the URL of the entry, resolved against the
	// repository, serves the chart as pushed, for GET and HEAD.
	dl := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/"+e.URLs[0], "member", nil)
	if dl.Code != http.StatusOK || !bytes.Equal(dl.Body.Bytes(), c.archive) || dl.Header().Get("Content-Length") == "" {
		t.Fatalf("download = %d", dl.Code)
	}
	if head := s.classic(http.MethodHead, "/helm/"+s.regA.Slug+"/"+e.URLs[0], "member", nil); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD = %d with %d bytes", head.Code, head.Body.Len())
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-9.9.9.tgz", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown version = %d", rec.Code)
	}

	// Another registry of the tenant has none of it.
	if versions, rec := s.indexVersions(s.regB, "member"); rec.Code != http.StatusOK || len(versions) != 0 {
		t.Fatalf("another registry's index = %d %v", rec.Code, versions)
	}
	if rec := s.do(s.regB.Hostname, http.MethodGet, "/v2/charts/mychart/manifests/1.0.0", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("pull from another registry = %d", rec.Code)
	}

	// The chart's name is recorded as hosted.
	hosted, err := s.everHosted.Has(t.Context(), s.tenantID, registries.Helm, "mychart")
	if err != nil || !hosted {
		t.Fatalf("ever hosted = %v %v", hosted, err)
	}
	// The push is audited and the downloads are metered.
	if s.audit.count(audit.ActionHostedPublish) == 0 || s.meter.bytes == 0 {
		t.Fatalf("audit %v, metered %d", s.audit.actions(), s.meter.bytes)
	}
}

func TestIndexAndChartAnswerConditionalRequests(t *testing.T) {
	s := newStack(t)
	index := "/helm/" + s.regA.Slug + "/index.yaml"
	if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	first := s.classic(http.MethodGet, index, "member", nil)
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" {
		t.Fatalf("index = %d, ETag %q", first.Code, etag)
	}
	// The generation time differs between requests; the tag must not.
	time.Sleep(2 * time.Millisecond)
	again := s.classic(http.MethodGet, index, "member", nil)
	if again.Header().Get("ETag") != etag {
		t.Fatalf("ETag changed without a change: %q then %q", etag, again.Header().Get("ETag"))
	}
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		rec := s.classic(http.MethodGet, index, "member", nil, "If-None-Match", inm)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
			t.Errorf("If-None-Match %s = %d with %d bytes", inm, rec.Code, rec.Body.Len())
		}
	}
	// A conditional request still needs permission to read.
	if rec := s.classic(http.MethodGet, index, "ocipull", nil, "If-None-Match", etag); rec.Code != http.StatusForbidden {
		t.Fatalf("conditional request without %s = %d", rbac.PermissionHelmPull, rec.Code)
	}

	// A new version changes the tag, and the old one now gets the full index.
	if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", "1.1.0", "b"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	rec := s.classic(http.MethodGet, index, "member", nil, "If-None-Match", etag)
	if rec.Code != http.StatusOK || rec.Header().Get("ETag") == etag || !strings.Contains(rec.Body.String(), "1.1.0") {
		t.Fatalf("index after a push = %d, ETag %q", rec.Code, rec.Header().Get("ETag"))
	}

	// The chart download carries the digest as its tag.
	chartURL := "/helm/" + s.regA.Slug + "/charts/mychart/mychart-1.0.0.tgz"
	dl := s.classic(http.MethodGet, chartURL, "member", nil)
	tag := dl.Header().Get("ETag")
	if dl.Code != http.StatusOK || tag == "" {
		t.Fatalf("chart = %d, ETag %q", dl.Code, tag)
	}
	if rec := s.classic(http.MethodGet, chartURL, "member", nil, "If-None-Match", tag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("conditional chart = %d with %d bytes", rec.Code, rec.Body.Len())
	}
}

func TestIndexListsVersionsNewestFirst(t *testing.T) {
	s := newStack(t)
	for _, v := range []string{"1.0.0", "1.10.0", "1.2.0", "2.0.0-rc.1"} {
		if rec := s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", v, v), created1); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", v, rec.Code, rec.Body)
		}
	}
	got, rec := s.indexVersions(s.regA, "member")
	want := []string{"2.0.0-rc.1", "1.10.0", "1.2.0", "1.0.0"}
	if rec.Code != http.StatusOK || strings.Join(got["mychart"], " ") != strings.Join(want, " ") {
		t.Fatalf("versions = %v, want %v", got["mychart"], want)
	}
	// A version with build metadata is pushed under a tag with an underscore
	// and listed, and downloaded, as it was published.
	plus := newChart(t, "mychart", "3.0.0+build.7", "p")
	if rec := s.push(s.regA.Hostname, "member", "mychart", plus, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push with build metadata = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-3.0.0+build.7.tgz", "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), plus.archive) {
		t.Fatalf("download of a version with build metadata = %d", rec.Code)
	}
}

func TestPushingTheSameChartAgainIsAccepted(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	// helm package of unchanged files gives a new manifest each time, because
	// its creation time follows the file's modification time.
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("first push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created2); rec.Code != http.StatusCreated {
		t.Fatalf("second push = %d %s", rec.Code, rec.Body)
	}
	// The tag follows the newest manifest; the index lists the version once.
	rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "member", nil)
	if !bytes.Equal(rec.Body.Bytes(), c.manifest(created2)) {
		t.Fatalf("tag points at %s", rec.Body)
	}
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.0.0" {
		t.Fatalf("index = %v", got)
	}
}

func TestAPublishedVersionCannotChangeContent(t *testing.T) {
	s := newStack(t)
	first, other := newChart(t, "mychart", "1.0.0", "a"), newChart(t, "mychart", "1.0.0", "b")
	if rec := s.push(s.regA.Hostname, "member", "mychart", first, created1); rec.Code != http.StatusCreated {
		t.Fatalf("first push = %d %s", rec.Code, rec.Body)
	}
	// Refused at the manifest push by digest, which comes before the tag.
	rec := s.push(s.regA.Hostname, "member", "mychart", other, created1)
	wantOCIError(t, rec, http.StatusConflict, "DENIED", "other content")
	// Refused under another repository of the chart's name too, and in the
	// classic upload.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "other/mychart", other, created1), http.StatusConflict, "DENIED", "repository")
	if rec := s.chartMuseumUpload(s.regA, "member", other.archive, nil); rec.Code != http.StatusConflict {
		t.Fatalf("upload of changed content = %d %s", rec.Code, rec.Body)
	}
	// The registry still serves what was published.
	dl := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil)
	if !bytes.Equal(dl.Body.Bytes(), first.archive) {
		t.Fatal("the published version changed")
	}
	// The same content under a spelling of the version that differs in build
	// metadata is the same version.
	build := newChart(t, "mychart", "1.0.0+build.1", "c")
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", build, created1), http.StatusConflict, "DENIED", "other content")
}

func TestProvenanceCanBeAddedButNotDropped(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push without provenance = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz.prov", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("provenance of a chart without any = %d", rec.Code)
	}
	signed := c.withProv("-----BEGIN PGP SIGNED MESSAGE-----\nsigned\n")
	if rec := s.push(s.regA.Hostname, "member", "mychart", signed, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push that adds provenance = %d %s", rec.Code, rec.Body)
	}
	// Helm fetches the provenance file next to the chart for --verify.
	prov := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz.prov", "member", nil)
	if prov.Code != http.StatusOK || !bytes.Equal(prov.Body.Bytes(), signed.prov) {
		t.Fatalf("provenance = %d %s", prov.Code, prov.Body)
	}
	// The tag now points at the manifest that has it.
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "member", nil); !bytes.Equal(rec.Body.Bytes(), signed.manifest(created1)) {
		t.Fatalf("tag points at %s", rec.Body)
	}

	// A push or an upload without it would drop it.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "provenance exists")
	rec := s.chartMuseumUpload(s.regA, "member", c.archive, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "provenance exists") {
		t.Fatalf("upload that drops provenance = %d %s", rec.Code, rec.Body)
	}
	// Uploading it again with the file is fine.
	if rec := s.chartMuseumUpload(s.regA, "member", c.archive, signed.prov); rec.Code != http.StatusCreated {
		t.Fatalf("upload with provenance = %d %s", rec.Code, rec.Body)
	}
}

func TestOnlyWellFormedChartsAreAccepted(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")

	// The chart's name is the last component of its repository.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "charts/other", c, created1), http.StatusBadRequest, "MANIFEST_INVALID", "last component")

	// The version is a semantic version.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", newChart(t, "mychart", "1.0", "a"), created1), http.StatusBadRequest, "MANIFEST_INVALID", "semantic version")

	// The tag is the version, with a plus sign written as an underscore.
	for _, blob := range [][]byte{c.config, c.archive} {
		start := s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", "member", nil)
		s.do(s.regA.Hostname, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob)
	}
	m := c.manifest(created1)
	wantOCIError(t, s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/latest", "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest),
		http.StatusBadRequest, "TAG_INVALID", "1.0.0")

	// Only Helm charts: an image, or a chart config that disagrees with the
	// archive it carries.
	imageConfig := []byte(`{"architecture":"amd64"}`)
	start := s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", "member", nil)
	s.do(s.regA.Hostname, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(imageConfig), "member", imageConfig)
	image, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": sum(imageConfig), "size": len(imageConfig)},
		"layers":        []any{},
	})
	wantOCIError(t, s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/1.0.0", "member", image, "Content-Type", ociregistry.MediaTypeOCIManifest),
		http.StatusBadRequest, "MANIFEST_INVALID", "Helm charts")

	liar := newChart(t, "mychart", "1.0.0", "a")
	liar.config = []byte(`{"name":"mychart","version":"9.9.9"}`)
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", liar, created1), http.StatusBadRequest, "MANIFEST_INVALID", "declares")

	// None of it left anything behind.
	if got, _ := s.indexVersions(s.regA, "member"); len(got) != 0 {
		t.Fatalf("index = %v", got)
	}
}

func TestAChartNameLivesInOneRepository(t *testing.T) {
	s := newStack(t)
	if rec := s.push(s.regA.Hostname, "member", "team-a/mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("first push = %d %s", rec.Code, rec.Body)
	}
	rec := s.push(s.regA.Hostname, "member", "team-b/mychart", newChart(t, "mychart", "2.0.0", "b"), created1)
	wantOCIError(t, rec, http.StatusConflict, "DENIED", `"team-a/mychart"`)
	if rec := s.push(s.regA.Hostname, "member", "team-a/mychart", newChart(t, "mychart", "2.0.0", "b"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("second version at the bound repository = %d %s", rec.Code, rec.Body)
	}
	// The classic upload puts a known name where it already lives, and a new
	// one in the repository of its own name.
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "mychart", "3.0.0", "c").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/team-a/mychart/manifests/3.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("uploaded version at the bound repository = %d", rec.Code)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "fresh", "1.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload of a new name = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/fresh/manifests/1.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("uploaded chart in the repository of its own name = %d", rec.Code)
	}
	// A name pushed first through the classic upload then belongs to that
	// repository for OCI pushes.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "elsewhere/fresh", newChart(t, "fresh", "2.0.0", "b"), created1), http.StatusConflict, "DENIED", `"fresh"`)
	// The binding is per registry.
	if rec := s.push(s.regB.Hostname, "member", "team-b/mychart", newChart(t, "mychart", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
		t.Fatalf("the same name in another registry = %d %s", rec.Code, rec.Body)
	}
}

func TestDeletingATagRemovesTheChartVersionForGood(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	keep := newChart(t, "mychart", "1.1.0", "k")
	for _, ch := range []chart{c, keep} {
		if rec := s.push(s.regA.Hostname, "member", "mychart", ch, created1); rec.Code != http.StatusCreated {
			t.Fatalf("push = %d %s", rec.Code, rec.Body)
		}
	}
	// A second manifest of the same version, as a push with provenance makes.
	signed := c.withProv("signature")
	if rec := s.push(s.regA.Hostname, "member", "mychart", signed, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push with provenance = %d %s", rec.Code, rec.Body)
	}

	// Helm has no protocol yank: deleting the tag removes the version. It
	// needs helm:delete, which a publisher that may push lacks.
	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/1.0.0", "member", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), string(rbac.PermissionHelmDelete)) {
		t.Fatalf("delete as a publisher = %d %s", rec.Code, rec.Body)
	}
	if n := s.audit.count(audit.ActionHostedRefused); n != 1 {
		t.Fatalf("audit actions = %v, want the refused delete", s.audit.actions())
	}
	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/1.0.0", "helmdelete", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	// It answers 404 at once on the index, the download, the provenance and
	// the OCI pull, by tag and by digest of either manifest.
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.1.0" {
		t.Fatalf("index = %v", got)
	}
	for _, path := range []string{"/charts/mychart/mychart-1.0.0.tgz", "/charts/mychart/mychart-1.0.0.tgz.prov"} {
		if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+path, "member", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}
	for _, ref := range []string{"1.0.0", sum(c.manifest(created1)), sum(signed.manifest(created1))} {
		if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+ref, "member", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("pull of %s = %d", ref, rec.Code)
		}
	}
	// The other version is untouched.
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.1.0.tgz", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("other version = %d", rec.Code)
	}

	// Publishing it again is refused, however it comes: a new manifest of the
	// same chart, another repository, the classic upload.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")
	if rec := s.chartMuseumUpload(s.regA, "member", c.archive, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "removed") {
		t.Fatalf("upload of a removed version = %d %s", rec.Code, rec.Body)
	}
	// Another registry keeps its own version.
	if rec := s.push(s.regB.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("the same version in another registry = %d %s", rec.Code, rec.Body)
	}

	// An administrator's restore brings back every manifest and clears the
	// tombstone.
	rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/helm-charts/restore", "admin", map[string]any{"name": "mychart", "version": "1.0.0"})
	if rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.1.0 1.0.0" {
		t.Fatalf("index after the restore = %v", got)
	}
	for _, m := range [][]byte{c.manifest(created1), signed.manifest(created1)} {
		if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+sum(m), "member", nil); rec.Code != http.StatusOK {
			t.Fatalf("pull of a restored manifest = %d", rec.Code)
		}
	}
	// The version can be pushed again (with its provenance, which it has).
	if rec := s.push(s.regA.Hostname, "member", "mychart", signed, created2); rec.Code != http.StatusCreated {
		t.Fatalf("push after the restore = %d %s", rec.Code, rec.Body)
	}
}

func TestAdministratorsRemoveRestoreAndPurgeChartVersions(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	body := map[string]any{"name": "mychart", "version": "1.0.0"}

	// Removing, restoring and purging need their permissions; a publisher has
	// none, and helm:delete removes but does not restore or purge.
	for _, op := range []string{"remove", "restore", "purge"} {
		if rec := s.api(http.MethodPost, path+"/"+op, "member", body); rec.Code != http.StatusForbidden {
			t.Fatalf("%s as a publisher = %d", op, rec.Code)
		}
	}
	for _, op := range []string{"restore", "purge"} {
		if rec := s.api(http.MethodPost, path+"/"+op, "helmdelete", body); rec.Code != http.StatusForbidden {
			t.Fatalf("%s with %s = %d", op, rbac.PermissionHelmDelete, rec.Code)
		}
	}
	// A live version cannot be purged, or restored.
	if rec := s.api(http.MethodPost, path+"/purge", "admin", body); rec.Code != http.StatusConflict {
		t.Fatalf("purge of a live version = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusConflict {
		t.Fatalf("restore of a live version = %d %s", rec.Code, rec.Body)
	}

	// Removal, restore and purge never check the license.
	s.license.set(false)
	rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0", "reason": "bad build"})
	var res ChartAdminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != http.StatusOK || res.State != "removed" || len(res.Digests) != 1 {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("download after the removal = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusNotFound {
		t.Fatalf("second removal = %d, want 404", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("download after the restore = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("removal = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodPost, path+"/purge", "admin", body); rec.Code != http.StatusOK {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}
	// A purged version stays gone: it cannot be restored or published again.
	if rec := s.api(http.MethodPost, path+"/restore", "admin", body); rec.Code != http.StatusConflict {
		t.Fatalf("restore of a purged version = %d %s", rec.Code, rec.Body)
	}
	s.license.set(true)
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created2), http.StatusConflict, "DENIED", "removed")

	// Bad input is a 422, and an unknown chart or registry a 404.
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "MyChart", "version": "1.0.0"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad name = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "one"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad version = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "nosuch", "version": "1.0.0"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown chart = %d", rec.Code)
	}
	if rec := s.api(http.MethodPost, "/registries/00000000-0000-4000-8000-000000000001/helm-charts/remove", "admin", body); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown registry = %d", rec.Code)
	}
	if s.audit.count(audit.ActionHostedRestore) != 1 || s.audit.count(audit.ActionHostedPurge) != 1 || s.audit.count(audit.ActionHostedDelete) == 0 {
		t.Fatalf("audit = %v", s.audit.actions())
	}
}

// ChartAdminResult mirrors the body of the admin removal calls.
type ChartAdminResult struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	State   string   `json:"state"`
	Digests []string `json:"digests"`
}

func TestChartMuseumUploadAndDelete(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	signed := c.withProv("signature")

	rec := s.chartMuseumUpload(s.regA, "member", c.archive, signed.prov)
	if rec.Code != http.StatusCreated || strings.TrimSpace(rec.Body.String()) != `{"saved":true}` {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	// Uploading it again changes nothing.
	if rec := s.chartMuseumUpload(s.regA, "member", c.archive, signed.prov); rec.Code != http.StatusCreated {
		t.Fatalf("second upload = %d %s", rec.Code, rec.Body)
	}
	// An uploaded chart is a chart pushed: it is pulled with helm pull oci://
	// and listed, with its provenance.
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/blobs/"+sum(c.archive), "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.archive) {
		t.Fatalf("pull of the uploaded chart = %d", rec.Code)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz.prov", "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), signed.prov) {
		t.Fatalf("provenance of the uploaded chart = %d", rec.Code)
	}
	if got, _ := s.indexVersions(s.regA, "member"); strings.Join(got["mychart"], " ") != "1.0.0" {
		t.Fatalf("index = %v", got)
	}
	if hosted, _ := s.everHosted.Has(t.Context(), s.tenantID, registries.Helm, "mychart"); !hosted {
		t.Fatal("the uploaded chart's name is not recorded as hosted")
	}

	// A chart name that is not a valid OCI repository name is refused, with a
	// message that names the rule.
	rec = s.chartMuseumUpload(s.regA, "member", newChart(t, "MyChart", "1.0.0", "a").archive, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "OCI repository name") {
		t.Fatalf("upload of MyChart = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "my_chart.", "1.0.0", "a").archive, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload of my_chart. = %d %s", rec.Code, rec.Body)
	}
	// Other things that are not a chart.
	if rec := s.chartMuseumUpload(s.regA, "member", []byte("not a chart"), nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload of garbage = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload without a chart = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "badver", "latest", "a").archive, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload of a chart whose version is not semver = %d %s", rec.Code, rec.Body)
	}

	// DELETE removes the version as an administrator's removal does. It needs
	// helm:delete, which a publisher that may upload lacks; the refusal is
	// audited.
	refused := s.audit.count(audit.ActionHostedRefused)
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", "member", nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), string(rbac.PermissionHelmDelete)) {
		t.Fatalf("delete as a publisher = %d %s", rec.Code, rec.Body)
	}
	if n := s.audit.count(audit.ActionHostedRefused); n != refused+1 {
		t.Fatalf("audit actions = %v, want the refused delete", s.audit.actions())
	}
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", "helmdelete", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", "admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", rec.Code)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", c.archive, signed.prov); rec.Code != http.StatusConflict {
		t.Fatalf("upload after the delete = %d %s", rec.Code, rec.Body)
	}
}

func TestAdminUploadAndList(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")

	rec := s.adminUpload(s.regA, "admin", c.archive, nil)
	var pub struct {
		Name, Version, Repository string
		ChartDigest               string `json:"chart_digest"`
		SizeBytes                 int64  `json:"size_bytes"`
		HasProvenance             bool   `json:"has_provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pub); err != nil || rec.Code != http.StatusCreated ||
		pub.Name != "mychart" || pub.Version != "1.0.0" || pub.Repository != "mychart" || pub.ChartDigest != sum(c.archive) || pub.SizeBytes != int64(len(c.archive)) {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	list := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/helm-charts", "admin", nil)
	var got struct {
		Data []struct {
			Name, Version, Repository string
			ChartDigest               string `json:"chart_digest"`
		}
	}
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || list.Code != http.StatusOK || len(got.Data) != 1 || got.Data[0].Name != "mychart" || got.Data[0].ChartDigest != sum(c.archive) {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}

	// Errors are the admin API's.
	rec = s.adminUpload(s.regA, "admin", newChart(t, "MyChart", "1.0.0", "a").archive, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"validation_error"`) {
		t.Fatalf("upload of an invalid name = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminUpload(s.regA, "admin", newChart(t, "mychart", "1.0.0", "b").archive, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Fatalf("upload of changed content = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminUpload(s.regA, "admin", nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upload without a chart = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminUpload(s.regA, "readonly", c.archive, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("upload as reader = %d", rec.Code)
	}
	// Another tenant's administrator cannot see or change the registry.
	if rec := s.adminUpload(s.regA, "stranger", c.archive, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("upload by another tenant = %d", rec.Code)
	}
	if rec := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/helm-charts", "stranger", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("list by another tenant = %d", rec.Code)
	}
	// Without a license nothing is uploaded; the list still works.
	s.license.set(false)
	rec = s.adminUpload(s.regA, "admin", newChart(t, "other", "1.0.0", "a").archive, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "quota_exceeded") {
		t.Fatalf("upload without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodGet, "/registries/"+s.regA.ID+"/helm-charts", "admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("list without a license = %d", rec.Code)
	}
}

func TestPermissionsOfReadsAndWrites(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	index, chartURL := "/helm/"+s.regA.Slug+"/index.yaml", "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz"

	// Without a token, the classic repository challenges with Basic.
	rec := s.classic(http.MethodGet, index, "", nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("anonymous index = %d %v", rec.Code, rec.Header())
	}
	if rec := s.classic(http.MethodGet, index, "nonsense", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d", rec.Code)
	}

	// Reads need helm:pull, on the classic routes and the OCI wire alike;
	// oci:pull, which is for Docker, grants nothing here.
	for _, tc := range []struct {
		token string
		want  int
	}{{"member", 200}, {"readonly", 200}, {"helmread", 200}, {"ocipull", 403}, {"helmpush", 403}} {
		if rec := s.classic(http.MethodGet, index, tc.token, nil); rec.Code != tc.want {
			t.Errorf("index as %s = %d, want %d", tc.token, rec.Code, tc.want)
		}
		if rec := s.classic(http.MethodGet, chartURL, tc.token, nil); rec.Code != tc.want {
			t.Errorf("chart as %s = %d, want %d", tc.token, rec.Code, tc.want)
		}
		for _, path := range []string{"/v2/mychart/manifests/1.0.0", "/v2/mychart/blobs/" + sum(c.archive)} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				if rec := s.do(s.regA.Hostname, method, path, tc.token, nil); rec.Code != tc.want {
					t.Errorf("%s %s as %s = %d, want %d", method, path, tc.token, rec.Code, tc.want)
				}
			}
		}
		if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/tags/list", tc.token, nil); rec.Code != tc.want {
			t.Errorf("tags as %s = %d, want %d", tc.token, rec.Code, tc.want)
		}
	}
	rec = s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "ocipull", nil)
	if code, msg := decodeOCIError(t, rec); code != "DENIED" || !strings.Contains(msg, string(rbac.PermissionHelmPull)) {
		t.Fatalf("refusal = %s: %s", code, msg)
	}
	// helm registry login works for a token that can only push.
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/", "helmpush", nil); rec.Code != http.StatusOK {
		t.Fatalf("version probe as a pusher = %d", rec.Code)
	}

	// Writes need helm:publish, not oci:publish, in every way of writing.
	next := newChart(t, "mychart", "2.0.0", "b")
	for _, tok := range []string{"readonly", "ocipush", "ocipull"} {
		wantOCIError(t, s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", tok, nil), http.StatusForbidden, "DENIED", string(rbac.PermissionHelmPublish))
		if rec := s.chartMuseumUpload(s.regA, tok, next.archive, nil); rec.Code != http.StatusForbidden {
			t.Errorf("upload as %s = %d", tok, rec.Code)
		}
		if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("delete as %s = %d", tok, rec.Code)
		}
		if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/1.0.0", tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("OCI delete as %s = %d", tok, rec.Code)
		}
	}
	// Reading is not needed to push.
	if rec := s.push(s.regA.Hostname, "helmpush", "mychart", next, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push as a pusher = %d %s", rec.Code, rec.Body)
	}
	if got := s.audit.count(audit.ActionHostedRefused); got < 3 {
		t.Fatalf("refused attempts audited: %d", got)
	}

	// Another tenant's token is no use on a registry that is not its own:
	// a hostname is global, so it is refused; a slug is the tenant's own, so the
	// registry is not found.
	rec = s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "stranger", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("other tenant over OCI = %d", rec.Code)
	}
	if rec := s.classic(http.MethodGet, index, "stranger", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant's classic request = %d", rec.Code)
	}
	if rec := s.chartMuseumUpload(s.regA, "stranger", next.archive, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant's upload = %d", rec.Code)
	}
}

func TestLapsedLicenseKeepsReadsAndRemovalsAndRefusesPublishing(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	s.license.set(false)

	next := newChart(t, "mychart", "2.0.0", "b")
	rec := s.do(s.regA.Hostname, http.MethodPost, "/v2/mychart/blobs/uploads/", "member", nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("push without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", next.archive, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
		t.Fatalf("upload without a license = %d %s", rec.Code, rec.Body)
	}
	// Reads and removals carry on.
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("download without a license = %d", rec.Code)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull without a license = %d", rec.Code)
	}
	if got, _ := s.indexVersions(s.regA, "member"); len(got["mychart"]) != 1 {
		t.Fatalf("index without a license = %v", got)
	}
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/mychart/1.0.0", "admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("delete without a license = %d %s", rec.Code, rec.Body)
	}
}

func TestStrictModeHoldsChartNamesToReservations(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	c := newChart(t, "acme-web", "1.0.0", "a")

	// Nothing reserved: every way of publishing is refused, naming the rule.
	rec := s.push(s.regA.Hostname, "member", "charts/acme-web", c, created1)
	wantOCIError(t, rec, http.StatusForbidden, "DENIED", "strict mode")
	if _, msg := decodeOCIError(t, rec); !strings.Contains(msg, `"acme-web"`) || !strings.Contains(msg, "chart") {
		t.Fatalf("refusal = %s", msg)
	}
	rec = s.chartMuseumUpload(s.regA, "member", c.archive, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "strict mode") {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminUpload(s.regA, "admin", c.archive, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("admin upload = %d %s", rec.Code, rec.Body)
	}
	if hosted, _ := s.everHosted.Has(t.Context(), s.tenantID, registries.Helm, "acme-web"); hosted {
		t.Fatal("a refused push was recorded as hosted")
	}

	// A reservation is a literal prefix of the chart name, whatever the
	// repository path is.
	if rec := s.api(http.MethodPost, "/registries/"+s.regA.ID+"/reservations", "admin", map[string]any{"pattern": "acme-"}); rec.Code != http.StatusCreated {
		t.Fatalf("reserve = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.regA.Hostname, "member", "charts/acme-web", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push of a reserved name = %d %s", rec.Code, rec.Body)
	}
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "acme-db", "1.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload of a reserved name = %d %s", rec.Code, rec.Body)
	}
	wantOCIError(t, s.push(s.regA.Hostname, "member", "charts/other-web", newChart(t, "other-web", "1.0.0", "a"), created1), http.StatusForbidden, "DENIED", "strict mode")
	// Reads and removals are never held to reservations.
	if rec := s.classic(http.MethodDelete, "/helm/"+s.regA.Slug+"/api/charts/acme-db/1.0.0", "admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	// The same prefix cannot be reserved by another registry of the organization.
	if rec := s.api(http.MethodPost, "/registries/"+s.regB.ID+"/reservations", "admin", map[string]any{"pattern": "acme-"}); rec.Code != http.StatusConflict {
		t.Fatalf("overlapping reservation = %d %s", rec.Code, rec.Body)
	}
}

func TestAClassicOnlyRegistryServesTheRepository(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	signed := c.withProv("signature")

	// A registry without a hostname is a path-addressed chart repository: it
	// takes ChartMuseum uploads and serves the index and the downloads.
	if rec := s.chartMuseumUpload(s.regC, "member", c.archive, signed.prov); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if got, rec := s.indexVersions(s.regC, "member"); rec.Code != http.StatusOK || strings.Join(got["mychart"], " ") != "1.0.0" {
		t.Fatalf("index = %v", got)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regC.Slug+"/charts/mychart/mychart-1.0.0.tgz", "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.archive) {
		t.Fatalf("download = %d", rec.Code)
	}
	// A bearer token works as well as Basic.
	req := httptest.NewRequest(http.MethodGet, "/helm/"+s.regC.Slug+"/index.yaml", nil)
	req.Header.Set("Authorization", "Bearer member")
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer index = %d", rec.Code)
	}
	// An unknown slug is a 404, and so is the registry of another kind.
	if rec := s.classic(http.MethodGet, "/helm/nosuch/index.yaml", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown slug = %d", rec.Code)
	}
	// Methods the routes do not have are refused, saying which they take.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := s.classic(method, "/helm/"+s.regC.Slug+"/index.yaml", "member", nil)
		if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "GET") {
			t.Fatalf("%s index = %d %v", method, rec.Code, rec.Header())
		}
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regC.Slug+"/api/charts", "member", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET api/charts = %d", rec.Code)
	}
}

func TestRemovedRegistryServesNothing(t *testing.T) {
	s := newStack(t)
	if rec := s.chartMuseumUpload(s.regA, "member", newChart(t, "mychart", "1.0.0", "a").archive, nil); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	if rec := s.api(http.MethodDelete, "/registries/"+s.regA.ID, "admin", nil); rec.Code >= 300 {
		t.Fatalf("remove registry = %d %s", rec.Code, rec.Body)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("index of a removed registry = %d", rec.Code)
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/1.0.0", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("pull from a removed registry = %d", rec.Code)
	}
}
