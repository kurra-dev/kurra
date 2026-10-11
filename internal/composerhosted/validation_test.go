package composerhosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every upload that is not a valid Composer package is a 400 that says why and
// stores nothing.
func TestUpload_ValidationTable(t *testing.T) {
	big := strings.Repeat("a", 2<<20)
	cases := []struct {
		name    string
		version string
		zip     []byte
		want    string // substring of the error message
	}{
		{"missing version", "", pkgZip(t, "acme/widgets"), "missing \"version\""},
		{"missing zip", "1.0.0", nil, "missing \"zip\""},
		{"version not a version", "not a version", pkgZip(t, "acme/widgets"), "invalid version"},
		{"branch alias without dev-", "master", pkgZip(t, "acme/widgets"), "invalid version"},
		{"version with query syntax", "1.0.0?x=1", pkgZip(t, "acme/widgets"), "invalid version"},
		{"version with dot-dot", "dev-a/../b", pkgZip(t, "acme/widgets"), "invalid version"},
		{"not a zip", "1.0.0", []byte("this is not a zip"), "invalid package zip"},
		{"no composer.json", "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", files: map[string]string{}, manifest: map[string]any{"name": "acme/widgets"}, dir: "a/b/"}), "no composer.json"},
		{"composer.json not JSON", "1.0.0", buildRawManifestZip(t, "{not json"), "parse composer.json"},
		{"composer.json an array", "1.0.0", buildRawManifestZip(t, `["acme/widgets"]`), "parse composer.json"},
		{"composer.json null", "1.0.0", buildRawManifestZip(t, `null`), "not a JSON object"},
		{"composer.json too large", "1.0.0", buildRawManifestZip(t, `{"name":"acme/widgets","description":"`+big+`"}`), "larger than"},
		{"no name", "1.0.0", buildZip(t, zipSpec{manifest: map[string]any{"type": "library"}}), "\"name\" is invalid"},
		{"name not a string", "1.0.0", buildZip(t, zipSpec{manifest: map[string]any{"name": 7}}), "\"name\" is invalid"},
		{"name without vendor", "1.0.0", pkgZip(t, "widgets"), "\"name\" is invalid"},
		{"uppercase name", "1.0.0", pkgZip(t, "Acme/Widgets"), "\"name\" is invalid"},
		{"name with space", "1.0.0", pkgZip(t, "acme/wid gets"), "\"name\" is invalid"},
		{"name with a third segment", "1.0.0", pkgZip(t, "acme/widgets/extra"), "\"name\" is invalid"},
		{"declared version differs", "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{"version": "2.0.0"}}), "declares version"},
		{"declared version is not a version", "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", extra: map[string]any{"version": "banana"}}), "declares version"},
	}
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := e.upload(t, router, e.hosted, tc.version, tc.zip)
				if rec.Code != http.StatusBadRequest || !strings.Contains(errorMessage(t, rec), tc.want) {
					t.Fatalf("status = %d, body = %s; want 400 containing %q", rec.Code, rec.Body.String(), tc.want)
				}
			})
		}
		if e.blobs.Len() != 0 {
			t.Fatalf("%d objects stored by refused uploads", e.blobs.Len())
		}
	})
}

// errorMessage returns the message of an API error envelope.
func errorMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not an error envelope: %q", rec.Body.String())
	}
	return env.Error.Message
}

// buildRawManifestZip builds a zip whose composer.json is exactly raw.
func buildRawManifestZip(t *testing.T, raw string) []byte {
	t.Helper()
	return buildZipEntries(t, map[string]string{"composer.json": raw})
}

// What the manifest may look like when it is valid: at the root, one
// directory down, with a matching declared version in another spelling.
func TestUpload_ValidManifestLayouts(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", buildZip(t, zipSpec{name: "acme/flat"})), http.StatusCreated)
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", buildZip(t, zipSpec{name: "acme/wrapped", dir: "acme-wrapped-1a2b3c/"})), http.StatusCreated)
		requireStatus(t, e.upload(t, router, e.hosted, "v2.0.0", buildZip(t, zipSpec{name: "acme/declared", extra: map[string]any{"version": "2.0"}})), http.StatusCreated)

		// The shallowest composer.json is the package's own; a vendored one
		// two levels down is ignored.
		zipBytes := buildZipEntries(t, map[string]string{
			"composer.json":                      `{"name":"acme/outer"}`,
			"vendor/acme/inner/composer.json":    `{"name":"acme/inner"}`,
			"wrapped/composer.json":              `{"name":"acme/wrongdepth"}`,
			"wrapped/deeper/other/composer.json": `{"name":"acme/deep"}`,
		})
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", zipBytes), http.StatusCreated)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/outer.json"), "kurra_test"), http.StatusOK)
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/inner.json"), "kurra_test"), http.StatusNotFound)
	})
}
