package gomodhosted_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An upload that is not a valid module for its path and version is a 400 with
// the reason, and leaves nothing behind.
func TestUpload_ValidationTable(t *testing.T) {
	const mod = "example.com/acme/foo"
	goodZip := buildModuleZip(t, mod, "v1.0.0")

	// A zip with a symlink-free layout but a go.mod of another module.
	wrongGoMod := buildModuleZipFiles(t, mod, "v1.0.0", map[string]string{"go.mod": "module example.com/acme/other\n", "foo.go": "package foo\n"})
	unparsableGoMod := buildModuleZipFiles(t, mod, "v1.0.0", map[string]string{"go.mod": "module example.com/acme/foo\nrequire (\n", "foo.go": "package foo\n"})
	noModuleLine := buildModuleZipFiles(t, mod, "v1.0.0", map[string]string{"go.mod": "go 1.21\n", "foo.go": "package foo\n"})
	noGoMod := buildModuleZipFiles(t, mod, "v1.0.0", map[string]string{"foo.go": "package foo\n"})
	// A go.mod in a subdirectory makes that directory another module, which
	// the module zip layout excludes.
	wrongPrefix := buildModuleZip(t, "example.com/acme/other", "v1.0.0")
	v2Zip := buildModuleZip(t, "example.com/acme/foo/v2", "v2.0.0")

	cases := []struct {
		name            string
		module, version string
		zip             []byte
		want            string // a substring of the error message
	}{
		{"missing module", "", "v1.0.0", goodZip, "invalid module/version"},
		{"missing version", mod, "", goodZip, "invalid module/version"},
		{"missing zip", mod, "v1.0.0", nil, "missing \\\"zip\\\""},
		{"version without v", mod, "1.0.0", goodZip, "invalid module/version"},
		{"non semver version", mod, "latest", goodZip, "invalid module/version"},
		{"branch name", mod, "master", goodZip, "invalid module/version"},
		{"shorthand version", mod, "v1.0", goodZip, "canonical"},
		{"build metadata", mod, "v1.0.0+build", goodZip, "canonical"},
		{"major version without path suffix", mod, "v2.0.0", goodZip, "invalid module/version"},
		{"incompatible below v2", mod, "v1.0.0+incompatible", goodZip, "invalid module/version"},
		{"path suffix with the wrong major", mod + "/v2", "v1.0.0", v2Zip, "invalid module/version"},
		{"invalid module path", "Example", "v1.0.0", goodZip, "invalid module/version"},
		{"module path without a dot", "acme/foo", "v1.0.0", goodZip, "invalid module/version"},
		{"module path with traversal", "example.com/../foo", "v1.0.0", goodZip, "invalid module/version"},
		{"not a zip", mod, "v1.0.0", []byte("not a zip"), "invalid module zip"},
		{"zip for another module", mod, "v1.0.0", wrongPrefix, "invalid module zip"},
		{"go.mod of another module", mod, "v1.0.0", wrongGoMod, "declares module"},
		{"go.mod that does not parse", mod, "v1.0.0", unparsableGoMod, "does not parse"},
		{"go.mod without a module directive", mod, "v1.0.0", noModuleLine, "no module directive"},
		{"no go.mod", mod, "v1.0.0", noGoMod, "no go.mod"},
	}
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := e.upload(t, router, e.hosted, tc.module, tc.version, tc.zip)
				assertEnvelopeStatus(t, rec, http.StatusBadRequest)
				if !strings.Contains(rec.Body.String(), tc.want) {
					t.Fatalf("body = %s, want it to contain %q", rec.Body.String(), tc.want)
				}
			})
		}
		requireStatus(t, get(router, goPath(hostedSlug, mod+"/@v/list")), http.StatusNotFound)
		if e.blobs.Len() != 0 {
			t.Fatalf("%d objects stored by refused uploads", e.blobs.Len())
		}
	})
}

// A v2 module with the /v2 path suffix uploads and is served under it.
func TestUpload_MajorVersionSuffix(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const mod = "example.com/acme/foo/v2"
		e.mustUpload(t, router, mod, "v2.0.0", buildModuleZip(t, mod, "v2.0.0"))
		requireStatus(t, get(router, moduleURL(hostedSlug, mod, "v2.0.0.zip")), http.StatusOK)
		// The v1 path is a different module.
		requireStatus(t, get(router, goPath(hostedSlug, "example.com/acme/foo/@v/list")), http.StatusNotFound)
	})
}

// The module zip rules of the go command apply: the zip's own limits, no
// files outside the module's directory, no nested modules.
func TestUpload_ZipLayoutRules(t *testing.T) {
	const mod = "example.com/acme/foo"
	build := func(entries map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, content := range entries {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	prefix := mod + "@v1.0.0/"
	cases := map[string][]byte{
		"file outside the module directory": build(map[string]string{prefix + "go.mod": "module " + mod + "\n", "stray.go": "package x\n"}),
		"nested module":                     build(map[string]string{prefix + "go.mod": "module " + mod + "\n", prefix + "sub/go.mod": "module " + mod + "/sub\n"}),
		"go.mod in the wrong case":          build(map[string]string{prefix + "GO.MOD": "module " + mod + "\n"}),
		"duplicate go.mod path":             build(map[string]string{prefix + "go.mod": "module " + mod + "\n", prefix + "go.mod/x": "x"}),
	}
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for name, z := range cases {
			t.Run(name, func(t *testing.T) {
				rec := e.upload(t, router, e.hosted, mod, "v1.0.0", z)
				assertEnvelopeStatus(t, rec, http.StatusBadRequest)
			})
		}
	})
}

// A request that is not multipart, or has a broken multipart body, is a 400.
func TestUpload_MalformedBody(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for name, tc := range map[string]struct{ contentType, body string }{
		"json":                  {"application/json", `{"module":"x"}`},
		"truncated multipart":   {"multipart/form-data; boundary=xyz", "--xyz\r\nContent-Disposition: form-data; name=\"module\"\r\n\r\nexample.com/a"},
		"multipart no boundary": {"multipart/form-data", ""},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := serve(router, req)
			assertEnvelopeStatus(t, rec, http.StatusBadRequest)
		})
	}
}
