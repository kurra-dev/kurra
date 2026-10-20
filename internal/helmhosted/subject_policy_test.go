package helmhosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/helmhosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
)

// In a registry with signature_policy=require, an unsigned Helm chart
// (config + chart layer, no provenance) must not be storable by digest just
// because the manifest also carries a bogus subject descriptor.
func TestHelm_SubjectManifestByDigestCannotSmuggleUnsignedChart(t *testing.T) {
	s := newStack(t)
	signer := newSigner(t)
	s.setSignaturePolicy(&s.regA, registries.SignaturePolicyRequire)
	s.register(s.regA, signer)

	c := newChart(t, "mychart", "1.0.0", "a")
	// Control: an ordinary unsigned push is refused by the policy.
	wantOCIError(t, s.push(s.regA.Hostname, "member", "mychart", c, created1), http.StatusBadRequest, "MANIFEST_INVALID", "requires signed charts")

	s.putBlobs(t, s.regA.Hostname, "mychart", c.config, c.archive)
	m := subjectManifest(c)
	rec := s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+sum(m), "member", m, "Content-Type", ociregistry.MediaTypeOCIManifest)
	if rec.Code == http.StatusCreated {
		t.Fatalf("unsigned chart manifest with a bogus subject accepted (201) under signature_policy=require")
	}
	if got := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+sum(m), "member", nil, "Accept", ociregistry.MediaTypeOCIManifest); got.Code != http.StatusNotFound {
		t.Fatalf("manifest GET by digest = %d, want 404", got.Code)
	}
}

const (
	emptyConfigType = "application/vnd.oci.empty.v1+json"
	cosignSigType   = "application/vnd.dev.cosign.artifact.sig.v1+json"
)

// referrerManifest is an OCI image manifest attaching one layer to subject, as
// `cosign sign` and `oras attach` push it: the two-byte empty config, a
// non-Helm layer, an artifact type and a subject.
func referrerManifest(subjectDigest string, layer []byte, artifactType string) []byte {
	m := map[string]any{
		"schemaVersion": 2,
		"mediaType":     ociregistry.MediaTypeOCIManifest,
		"artifactType":  artifactType,
		"config":        map[string]any{"mediaType": emptyConfigType, "digest": sum([]byte("{}")), "size": 2},
		"layers":        []map[string]any{{"mediaType": "application/vnd.example.signature", "digest": sum(layer), "size": len(layer)}},
		"subject":       map[string]any{"mediaType": ociregistry.MediaTypeOCIManifest, "digest": subjectDigest, "size": 100},
	}
	b, _ := json.Marshal(m)
	return b
}

func (s *stack) putManifest(ref string, body []byte, contentType string) *httptest.ResponseRecorder {
	return s.do(s.regA.Hostname, http.MethodPut, "/v2/mychart/manifests/"+ref, "member", body, "Content-Type", contentType)
}

func (s *stack) referrers(t *testing.T, subject string) []string {
	t.Helper()
	rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/referrers/"+subject, "member", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("referrers = %d %s", rec.Code, rec.Body)
	}
	var idx struct {
		Manifests []struct {
			Digest string `json:"digest"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &idx); err != nil {
		t.Fatalf("referrers body %q: %v", rec.Body, err)
	}
	out := []string{}
	for _, m := range idx.Manifests {
		out = append(out, m.Digest)
	}
	return out
}

// A signature or attestation attached to a published chart is the use the
// subject field exists for: stored by digest, listed as a referrer, and served.
func TestHelm_ACosignStyleReferrerOfAPublishedChartIsAccepted(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	chartDigest := sum(c.manifest(created1))

	layer := []byte("a signature payload")
	s.putBlobs(t, s.regA.Hostname, "mychart", layer)
	ref := referrerManifest(chartDigest, layer, cosignSigType)
	if rec := s.putManifest(sum(ref), ref, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("referrer by digest = %d %s", rec.Code, rec.Body)
	}
	if got := s.referrers(t, chartDigest); len(got) != 1 || got[0] != sum(ref) {
		t.Fatalf("referrers = %v, want [%s]", got, sum(ref))
	}
	if rec := s.do(s.regA.Hostname, http.MethodGet, "/v2/mychart/manifests/"+sum(ref), "member", nil, "Accept", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusOK {
		t.Fatalf("referrer GET by digest = %d %s", rec.Code, rec.Body)
	}
	// The referrer is not a chart version.
	if got, _ := s.indexVersions(s.regA, "member"); len(got["mychart"]) != 1 {
		t.Fatalf("index = %v", got)
	}
}

// An artifact may be attached to a manifest that has not been tagged yet.
func TestHelm_AReferrerOfAnUntaggedManifestOfTheRepositoryIsAccepted(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	s.putBlobs(t, s.regA.Hostname, "mychart", c.config, c.archive)
	m := c.manifest(created1)
	if rec := s.putManifest(sum(m), m, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("chart by digest = %d %s", rec.Code, rec.Body)
	}
	layer := []byte("an sbom")
	s.putBlobs(t, s.regA.Hostname, "mychart", layer)
	ref := referrerManifest(sum(m), layer, "application/spdx+json")
	if rec := s.putManifest(sum(ref), ref, ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("referrer = %d %s", rec.Code, rec.Body)
	}
}

func TestHelm_AReferrerIsHeldToTheRules(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	subject := sum(c.manifest(created1))
	layer := []byte("a signature payload")
	s.putBlobs(t, s.regA.Hostname, "mychart", layer)

	// body builds a referrer of subject, then edits the generic map.
	body := func(edit func(m map[string]any)) []byte {
		var m map[string]any
		if err := json.Unmarshal(referrerManifest(subject, layer, cosignSigType), &m); err != nil {
			t.Fatal(err)
		}
		edit(m)
		b, _ := json.Marshal(m)
		return b
	}
	cfg := func(m map[string]any) map[string]any { return m["config"].(map[string]any) }
	layer0 := func(m map[string]any) map[string]any { return m["layers"].([]any)[0].(map[string]any) }

	cases := []struct {
		name        string
		body        []byte
		contentType string
		tag         string
		contains    string
	}{
		{"under a tag", referrerManifest(subject, layer, cosignSigType), ociregistry.MediaTypeOCIManifest, "1.0.1", "pushed by digest"},
		{"subject not in the repository", referrerManifest(sum([]byte("nothing")), layer, cosignSigType), ociregistry.MediaTypeOCIManifest, "", "is not a manifest of the repository"},
		{"an index", body(func(m map[string]any) {
			delete(m, "config")
			delete(m, "layers")
			delete(m, "artifactType")
			m["mediaType"] = ociregistry.MediaTypeOCIIndex
			m["manifests"] = []any{}
		}), ociregistry.MediaTypeOCIIndex, "", "OCI image manifest"},
		{"a Docker schema 2 manifest", body(func(m map[string]any) {
			delete(m, "artifactType")
			m["mediaType"] = ociregistry.MediaTypeDockerManifest
		}), ociregistry.MediaTypeDockerManifest, "", "OCI image manifest"},
		{"Helm config", body(func(m map[string]any) { cfg(m)["mediaType"] = helmhosted.MediaTypeConfig }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"Helm artifact type", body(func(m map[string]any) { m["artifactType"] = helmhosted.MediaTypeConfig }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"chart layer", body(func(m map[string]any) { layer0(m)["mediaType"] = helmhosted.MediaTypeChart }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"provenance layer", body(func(m map[string]any) { layer0(m)["mediaType"] = helmhosted.MediaTypeProv }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"upper-case Helm layer", body(func(m map[string]any) { layer0(m)["mediaType"] = strings.ToUpper(helmhosted.MediaTypeChart) }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"padded Helm artifact type", body(func(m map[string]any) { m["artifactType"] = " " + helmhosted.MediaTypeConfig + " " }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
		{"Helm layer with parameters", body(func(m map[string]any) { layer0(m)["mediaType"] = helmhosted.MediaTypeChart + "; v=1" }), ociregistry.MediaTypeOCIManifest, "", "cannot be a referrer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := sum(tc.body)
			if tc.tag != "" {
				ref = tc.tag
			}
			wantOCIError(t, s.putManifest(ref, tc.body, tc.contentType), http.StatusBadRequest, "MANIFEST_INVALID", tc.contains)
		})
	}

	// A referrer of a removed manifest is refused too.
	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	ref := referrerManifest(subject, layer, cosignSigType)
	wantOCIError(t, s.putManifest(sum(ref), ref, ociregistry.MediaTypeOCIManifest), http.StatusBadRequest, "MANIFEST_INVALID", "is not a manifest of the repository")
}

// A chart-shaped manifest with a subject cannot slip a version past the
// tombstone or immutability.
func TestHelm_ASubjectManifestCannotSkipImmutabilityOrTombstone(t *testing.T) {
	s := newStack(t)
	c := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", c, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "1.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}

	other := newChart(t, "mychart", "1.0.0", "b")
	s.putBlobs(t, s.regA.Hostname, "mychart", other.config, other.archive)
	m := subjectManifest(other)
	wantOCIError(t, s.putManifest(sum(m), m, ociregistry.MediaTypeOCIManifest), http.StatusBadRequest, "MANIFEST_INVALID", "cannot be a referrer")
	if got, _ := s.indexVersions(s.regA, "member"); len(got["mychart"]) != 0 {
		t.Fatalf("index = %v", got)
	}
}
