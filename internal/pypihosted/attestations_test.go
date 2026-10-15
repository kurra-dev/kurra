package pypihosted_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
)

// setAttestationPolicy sets the hosted registry's attestation policy; call it
// before the first request, as the resolver caches registries.
func setAttestationPolicy(e *env, policy string) {
	e.regs.mu.Lock()
	defer e.regs.mu.Unlock()
	for i := range e.regs.rows {
		if e.regs.rows[i].ID == hostedID {
			e.regs.rows[i].Settings = map[string]any{"attestations": policy}
		}
	}
}

func pip25Fixtures(t *testing.T) (wheel []byte, attestations string) {
	t.Helper()
	wheel, err := os.ReadFile(filepath.Join("testdata", "pip-25.2-py3-none-any.whl"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "pip-25.2-attestations-field.json"))
	if err != nil {
		t.Fatal(err)
	}
	return wheel, string(raw)
}

// uploadPip25With uploads the real pip 25.2 wheel with the given attestations
// field (none when empty).
func uploadPip25With(t *testing.T, router http.Handler, attestations string) *httptest.ResponseRecorder {
	t.Helper()
	wheel, _ := pip25Fixtures(t)
	spec := uploadSpec{name: "pip", version: "25.2", filetype: "bdist_wheel", content: wheel}
	if attestations != "" {
		spec.extra = map[string][]string{"attestations": {attestations}}
	}
	return upload(t, router, spec)
}

const pip25Path = "/pypi/main/integrity/pip/25.2/pip-25.2-py3-none-any.whl/provenance"

// Stored attestations are linked from the index (JSON and HTML) and served
// back as a PEP 740 provenance object with validators.
func TestProvenance_ServedBackAndLinkedFromIndex(t *testing.T) {
	e := newEnv(t)
	e.handler.Provenance = &fakeProvenanceIngester{}
	router := e.router()
	_, field := pip25Fixtures(t)
	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	mustUpload(t, router, uploadSpec{name: "plain", content: []byte("no attestations")})

	rec := get(router, "/pypi/main/simple/pip/", "kurra_test")
	var doc struct {
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.Files) != 1 {
		t.Fatalf("index = %s (%v)", rec.Body.String(), err)
	}
	wantURL := publicBase + "/pypi/main/integrity/pip/25.2/pip-25.2-py3-none-any.whl/provenance"
	if doc.Files[0]["provenance"] != wantURL {
		t.Fatalf("provenance = %v, want %s", doc.Files[0]["provenance"], wantURL)
	}
	html := send(router, http.MethodGet, "/pypi/main/simple/pip/", map[string]string{"Accept": htmlType}).Body.String()
	if !strings.Contains(html, `data-provenance="`+wantURL+`"`) {
		t.Fatalf("HTML index lacks data-provenance:\n%s", html)
	}
	if body := get(router, "/pypi/main/simple/plain/", "kurra_test").Body.String(); strings.Contains(body, "provenance") {
		t.Fatalf("a file without attestations advertises provenance: %s", body)
	}

	prov := get(router, pip25Path, "kurra_test")
	if prov.Code != http.StatusOK || prov.Header().Get("Content-Type") != "application/vnd.pypi.integrity.v1+json" {
		t.Fatalf("provenance: status = %d, Content-Type = %q, body = %s", prov.Code, prov.Header().Get("Content-Type"), prov.Body.String())
	}
	var got struct {
		Version int `json:"version"`
		Bundles []struct {
			Publisher    any   `json:"publisher"`
			Attestations []any `json:"attestations"`
		} `json:"attestation_bundles"`
	}
	if err := json.Unmarshal(prov.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	var sent []any
	if err := json.Unmarshal([]byte(field), &sent); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || len(got.Bundles) != 1 || got.Bundles[0].Publisher != nil || !reflect.DeepEqual(got.Bundles[0].Attestations, sent) {
		t.Fatalf("provenance object = %s, want version 1 with the attestations as uploaded", prov.Body.String())
	}

	etag := prov.Header().Get("ETag")
	if etag == "" || strings.HasPrefix(etag, "W/") {
		t.Fatalf("ETag = %q, want a strong tag", etag)
	}
	if rec := send(router, http.MethodGet, pip25Path, map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: status = %d, want 304", rec.Code)
	}
	if rec := send(router, http.MethodHead, pip25Path, nil); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// The bundle bytes are kept in a content-addressed object under the
// registry's storage prefix.
func TestProvenance_BundleStoredContentAddressed(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	_, field := pip25Fixtures(t)
	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d", rec.Code)
	}
	files, err := e.packages.ListFiles(t.Context(), "t1", hostedID, "pip")
	if err != nil || len(files) != 1 || files[0].ProvenanceSHA256 == "" {
		t.Fatalf("files = %+v (%v), want a provenance digest", files, err)
	}
	key := pypipackage.BlobKey(hostedID, files[0].ProvenanceSHA256)
	if ok, _ := e.blobs.Exists(t.Context(), key); !ok {
		t.Fatalf("no object at %s", key)
	}
	if got, _ := e.blobs.Get(t.Context(), key); got != nil {
		defer func() { _ = got.Close() }()
		stored, _ := io.ReadAll(got)
		var items []any
		if err := json.Unmarshal(stored, &items); err != nil || len(items) != 1 {
			t.Fatalf("stored object = %s (%v), want the attestations array", stored, err)
		}
	}
}

func TestProvenance_NotFoundCases(t *testing.T) {
	e := newEnv(t)
	e.handler.Provenance = &fakeProvenanceIngester{}
	router := e.router()
	_, field := pip25Fixtures(t)
	uploadPip25With(t, router, field)
	mustUpload(t, router, uploadSpec{name: "plain", content: []byte("x")})

	tests := []struct {
		name, path, token string
		want              int
	}{
		{"another spelling of the version", "/pypi/main/integrity/pip/25.2.0/pip-25.2-py3-none-any.whl/provenance", "kurra_test", http.StatusOK},
		{"a different version", "/pypi/main/integrity/pip/25.3/pip-25.2-py3-none-any.whl/provenance", "kurra_test", http.StatusNotFound},
		{"an invalid version", "/pypi/main/integrity/pip/zzz/pip-25.2-py3-none-any.whl/provenance", "kurra_test", http.StatusNotFound},
		{"an unknown file", "/pypi/main/integrity/pip/25.2/other.whl/provenance", "kurra_test", http.StatusNotFound},
		{"an unknown project", "/pypi/main/integrity/nope/25.2/pip-25.2-py3-none-any.whl/provenance", "kurra_test", http.StatusNotFound},
		{"a file without attestations", "/pypi/main/integrity/plain/1.0.0/plain-1.0.0.tar.gz/provenance", "kurra_test", http.StatusNotFound},
		{"a mirror", "/pypi/pypi/integrity/pip/25.2/pip-25.2-py3-none-any.whl/provenance", "kurra_test", http.StatusNotFound},
		{"another tenant", pip25Path, tokenOther, http.StatusNotFound},
		{"a bad token", pip25Path, "bad", http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if rec := get(router, tc.path, tc.token); rec.Code != tc.want {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	removeRelease(t, e, "pip", "25.2")
	if rec := get(router, pip25Path, "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("removed file: status = %d, want 404", rec.Code)
	}
}

func okVerifier() *fakeProvenanceIngester { return &fakeProvenanceIngester{} }

// What each policy does with an upload that carries no attestations, valid
// ones, ones that fail verification, a malformed field, and a verifier that
// errors; and with no verifier at all.
func TestAttestationPolicy_Matrix(t *testing.T) {
	_, valid := pip25Fixtures(t)
	type outcome struct {
		status    int
		published bool
		stored    bool // provenance kept and linked
		calls     int  // verifier calls
	}
	cases := []struct {
		name        string
		field       string
		verifier    func() *fakeProvenanceIngester // nil: no verifier
		ignore      outcome
		accept      outcome
		requireward outcome
	}{
		{
			name: "none", field: "", verifier: okVerifier,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, false, 0}, requireward: outcome{400, false, false, 0},
		},
		{
			name: "valid", field: valid, verifier: okVerifier,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, true, 1}, requireward: outcome{200, true, true, 1},
		},
		{
			name: "unverifiable", field: valid, verifier: func() *fakeProvenanceIngester { return &fakeProvenanceIngester{unverified: true} },
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, true, 1}, requireward: outcome{400, false, false, 1},
		},
		{
			name: "malformed", field: "not json", verifier: okVerifier,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, false, 0}, requireward: outcome{400, false, false, 0},
		},
		{
			name: "empty array", field: "[]", verifier: okVerifier,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, false, 0}, requireward: outcome{400, false, false, 0},
		},
		{
			name: "verifier error", field: valid, verifier: func() *fakeProvenanceIngester { return &fakeProvenanceIngester{err: errors.New("verifier down")} },
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, true, 1}, requireward: outcome{502, false, false, 1},
		},
		{
			name: "no verifier, none", field: "", verifier: nil,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, false, 0}, requireward: outcome{403, false, false, 0},
		},
		{
			name: "no verifier, attestations", field: valid, verifier: nil,
			ignore: outcome{200, true, false, 0}, accept: outcome{200, true, true, 0}, requireward: outcome{403, false, false, 0},
		},
	}
	for _, tc := range cases {
		for policy, want := range map[string]outcome{"ignore": tc.ignore, "accept": tc.accept, "require-valid": tc.requireward} {
			t.Run(tc.name+"/"+policy, func(t *testing.T) {
				e := newEnv(t)
				setAttestationPolicy(e, policy)
				var verifier *fakeProvenanceIngester
				if tc.verifier != nil {
					verifier = tc.verifier()
					e.handler.Provenance = verifier
				}
				gov := &fakeGovernance{}
				e.handler.Governance = gov
				router := e.router()
				blobs := e.blobs.Len()

				rec := uploadPip25With(t, router, tc.field)
				if rec.Code != want.status {
					t.Fatalf("status = %d, want %d, body = %s", rec.Code, want.status, rec.Body.String())
				}
				index := get(router, "/pypi/main/simple/pip/", "kurra_test")
				if published := index.Code == http.StatusOK && strings.Contains(index.Body.String(), "pip-25.2-py3-none-any.whl"); published != want.published {
					t.Fatalf("published = %v, want %v (index %d: %s)", published, want.published, index.Code, index.Body.String())
				}
				if !want.published && e.blobs.Len() != blobs {
					t.Fatalf("a refused upload wrote %d objects", e.blobs.Len()-blobs)
				}
				stored := get(router, pip25Path, "kurra_test").Code == http.StatusOK
				if stored != want.stored || (stored && !strings.Contains(index.Body.String(), "/integrity/pip/25.2/")) {
					t.Fatalf("provenance stored = %v, want %v", stored, want.stored)
				}
				if verifier != nil && len(verifier.calls) != want.calls {
					t.Fatalf("verifier calls = %d, want %d", len(verifier.calls), want.calls)
				}
				last := gov.last()
				if want.status == http.StatusOK && last.Kind != "publish" {
					t.Fatalf("last event = %+v, want a publish", last)
				}
				if want.status != http.StatusOK && (last.Kind != "refused" || !strings.Contains(last.Detail, "reason=")) {
					t.Fatalf("last event = %+v, want a refusal with a reason", last)
				}
			})
		}
	}
}

// Without a verifier the require-valid refusal says why, and refuses before
// the body is read.
func TestAttestationPolicy_RequireValidWithoutVerifierExplains(t *testing.T) {
	e := newEnv(t)
	setAttestationPolicy(e, "require-valid")
	rec := upload(t, e.router(), uploadSpec{})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "no attestation verifier") {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

// After a verifier outage a retried upload succeeds: the refused attempt left
// nothing behind.
func TestAttestationPolicy_RequireValidRetryAfterVerifierOutage(t *testing.T) {
	e := newEnv(t)
	setAttestationPolicy(e, "require-valid")
	verifier := &fakeProvenanceIngester{err: errors.New("down")}
	e.handler.Provenance = verifier
	router := e.router()
	_, field := pip25Fixtures(t)

	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusBadGateway {
		t.Fatalf("during the outage: status = %d, want 502", rec.Code)
	}
	verifier.err = nil
	if rec := uploadPip25With(t, router, field); rec.Code != http.StatusOK {
		t.Fatalf("retry: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := get(router, pip25Path, "kurra_test"); rec.Code != http.StatusOK {
		t.Fatalf("provenance after the retry: status = %d", rec.Code)
	}
}

// The verifier sees the file's own sha256 as the subject, each attestation of
// a multi-attestation upload is verified, and all must pass.
func TestAttestationPolicy_RequireValidChecksEveryAttestation(t *testing.T) {
	e := newEnv(t)
	setAttestationPolicy(e, "require-valid")
	verifier := &fakeProvenanceIngester{}
	e.handler.Provenance = verifier
	_, field := pip25Fixtures(t)
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(field), &items); err != nil || len(items) != 1 {
		t.Fatalf("fixture = %s (%v)", field, err)
	}
	two, _ := json.Marshal([]json.RawMessage{items[0], items[0]})

	if rec := uploadPip25With(t, e.router(), string(two)); rec.Code != http.StatusOK {
		t.Fatalf("upload: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(verifier.calls) != 2 || verifier.calls[0].digest != "sha256:6d67a2b4e7f14d8b31b8b52648866fa717f45a1eb70e83002f4331d07e953717" {
		t.Fatalf("verifier calls = %+v, want two, with the file's sha256 as the subject", verifier.calls)
	}
}

// The registry's publisher patterns go to the verifier with every
// attestation, and a bundle from a publisher it does not allow, which the
// verifier reports as not verified, is refused under require-valid.
func TestAttestationPolicy_PassesThePublishers(t *testing.T) {
	setup := func(t *testing.T, verifier *fakeProvenanceIngester) *env {
		e := newEnv(t)
		e.regs.mu.Lock()
		for i := range e.regs.rows {
			if e.regs.rows[i].ID == hostedID {
				e.regs.rows[i].Settings = map[string]any{"attestations": "require-valid", "attestation_publishers": []any{"https://github.com/pypa/*"}}
			}
		}
		e.regs.mu.Unlock()
		e.handler.Provenance = verifier
		return e
	}

	verifier := &fakeProvenanceIngester{}
	e := setup(t, verifier)
	if rec := uploadPip25(t, e.router()); rec.Code != http.StatusOK {
		t.Fatalf("allowed publisher: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(verifier.calls) != 1 || len(verifier.calls[0].publishers) != 1 || verifier.calls[0].publishers[0] != "https://github.com/pypa/*" {
		t.Fatalf("verifier calls = %+v, want the registry's publishers", verifier.calls)
	}

	e = setup(t, &fakeProvenanceIngester{unverified: true})
	rec := uploadPip25(t, e.router())
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "publisher this registry does not allow") {
		t.Fatalf("unlisted publisher: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}

var _ pypihosted.ProvenanceIngester = (*fakeProvenanceIngester)(nil)
