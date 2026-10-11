package nugethosted_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// zipOf builds a zip of the named entries.
func zipOf(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPushValidation(t *testing.T) {
	longID := "A" + strings.Repeat("b", 99)
	cases := []struct {
		name string
		pkg  func(t *testing.T) []byte
		want int
		text string
	}{
		{"valid", func(t *testing.T) []byte { return simple(t, "Acme.Widgets", "1.0.0") }, http.StatusCreated, ""},
		{"id at 100 characters", func(t *testing.T) []byte { return simple(t, longID, "1.0.0") }, http.StatusCreated, ""},
		{"id at 101 characters", func(t *testing.T) []byte { return simple(t, longID+"c", "1.0.0") }, http.StatusUnprocessableEntity, "max 100 characters"},
		{"non-ASCII id", func(t *testing.T) []byte { return simple(t, "Ünicode.Pkg", "1.0.0") }, http.StatusUnprocessableEntity, "kurra accepts ASCII package ids only"},
		{"Turkish dotted capital I", func(t *testing.T) []byte { return simple(t, "İ.Pkg", "1.0.0") }, http.StatusUnprocessableEntity, "ASCII package ids only"},
		{"id with a space", func(t *testing.T) []byte { return simple(t, "Acme Widgets", "1.0.0") }, http.StatusBadRequest, "not valid"},
		{"id with two dots", func(t *testing.T) []byte { return simple(t, "Acme..Widgets", "1.0.0") }, http.StatusBadRequest, "not valid"},
		{"id starting with a dot", func(t *testing.T) []byte { return simple(t, ".Acme", "1.0.0") }, http.StatusBadRequest, "not valid"},
		{"path traversal in id", func(t *testing.T) []byte {
			return buildNupkg(t, pkgOpts{id: "../../../etc/evil", nuspecName: "evil.nuspec"})
		}, http.StatusBadRequest, "not valid"},
		{"path traversal in version", func(t *testing.T) []byte { return simple(t, "Acme.Widgets", "../../../1.0.0") }, http.StatusBadRequest, "not a NuGet version"},
		{"version that is not NuGet's", func(t *testing.T) []byte { return simple(t, "Acme.Widgets", "latest") }, http.StatusBadRequest, "not a NuGet version"},
		{"five part version", func(t *testing.T) []byte { return simple(t, "Acme.Widgets", "1.0.0.0.0") }, http.StatusBadRequest, "not a NuGet version"},
		{"missing authors", func(t *testing.T) []byte { return buildNupkg(t, pkgOpts{omitAuthors: true}) }, http.StatusBadRequest, "missing <authors>"},
		{"missing description", func(t *testing.T) []byte { return buildNupkg(t, pkgOpts{omitDescription: true}) }, http.StatusBadRequest, "missing <description>"},
		{"no nuspec", func(t *testing.T) []byte { return buildNupkg(t, pkgOpts{omitNuspec: true}) }, http.StatusBadRequest, "no .nuspec"},
		{"two nuspecs at the root", func(t *testing.T) []byte { return buildNupkg(t, pkgOpts{extraNuspec: true}) }, http.StatusBadRequest, "more than one .nuspec"},
		{"nuspec only below the root", func(t *testing.T) []byte {
			return zipOf(t, map[string]string{"lib/Acme.nuspec": nuspecXML(pkgOpts{}.withDefaults())})
		}, http.StatusBadRequest, "no .nuspec"},
		{"not a zip", func(t *testing.T) []byte { return []byte("this is not a zip") }, http.StatusBadRequest, "not a valid .nupkg"},
		{"nuspec is not XML", func(t *testing.T) []byte {
			return zipOf(t, map[string]string{"Acme.nuspec": "{not xml"})
		}, http.StatusBadRequest, "parse .nuspec"},
		{"nuspec with another root element", func(t *testing.T) []byte {
			return zipOf(t, map[string]string{"Acme.nuspec": `<?xml version="1.0"?><project><metadata><id>A</id></metadata></project>`})
		}, http.StatusBadRequest, "parse .nuspec"},
		{"nuspec with an undefined entity", func(t *testing.T) []byte {
			raw := `<?xml version="1.0"?><!DOCTYPE package [<!ENTITY boom "boom">]><package><metadata><id>A</id><version>1.0.0</version><authors>&boom;</authors><description>d</description></metadata></package>`
			return zipOf(t, map[string]string{"Acme.nuspec": raw})
		}, http.StatusBadRequest, "parse .nuspec"},
		{"nuspec without a namespace", func(t *testing.T) []byte {
			raw := `<package><metadata><id>Plain.Pkg</id><version>1.0.0</version><authors>a</authors><description>d</description></metadata></package>`
			return zipOf(t, map[string]string{"Plain.Pkg.nuspec": raw})
		}, http.StatusCreated, ""},
		{"nuspec of an older schema", func(t *testing.T) []byte {
			raw := `<?xml version="1.0"?><package xmlns="http://schemas.microsoft.com/packaging/2010/07/nuspec.xsd"><metadata><id>Old.Pkg</id><version>1.0.0</version><authors>a</authors><description>d</description></metadata></package>`
			return zipOf(t, map[string]string{"Old.Pkg.nuspec": raw})
		}, http.StatusCreated, ""},
		{"nuspec in the XHTML namespace", func(t *testing.T) []byte {
			raw := `<package xmlns="http://www.w3.org/1999/xhtml"><metadata><id>X.Pkg</id><version>1.0.0</version><authors>a</authors><description>d</description></metadata></package>`
			return zipOf(t, map[string]string{"X.Pkg.nuspec": raw})
		}, http.StatusBadRequest, "namespace"},
		{"nuspec in the SVG namespace", func(t *testing.T) []byte {
			raw := `<package xmlns="http://www.w3.org/2000/svg"><metadata><id>X.Pkg</id><version>1.0.0</version><authors>a</authors><description>d</description></metadata></package>`
			return zipOf(t, map[string]string{"X.Pkg.nuspec": raw})
		}, http.StatusBadRequest, "namespace"},
		{"nuspec named unlike the id", func(t *testing.T) []byte {
			return buildNupkg(t, pkgOpts{id: "Named.Differently", nuspecName: "something-else.nuspec"})
		}, http.StatusCreated, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eachStore(t, func(t *testing.T, e *env) {
				rec := push(e.router(), hostedURL, tc.pkg(t), t)
				if rec.Code != tc.want {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
				}
				if tc.text != "" && !strings.Contains(rec.Body.String(), tc.text) {
					t.Fatalf("body = %q, want it to contain %q", rec.Body.String(), tc.text)
				}
				if tc.want != http.StatusCreated {
					// Nothing was published or stored.
					if e.blobs.Len() != 0 {
						t.Fatalf("%d objects stored for a refused push", e.blobs.Len())
					}
				}
			})
		})
	}
}

// The package is the first part of the multipart body whatever it is named,
// and a body that is not multipart, or has no part, is a 400.
func TestPushBodyShapes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")

		body, ct := multipartBody(t, "whatever", nupkg)
		req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", bytes.NewReader(body))
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-NuGet-ApiKey", "kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		requireStatus(t, rec, http.StatusCreated)

		for name, mk := range map[string]func() *http.Request{
			"not multipart": func() *http.Request {
				req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", bytes.NewReader(nupkg))
				req.Header.Set("Content-Type", "application/octet-stream")
				return req
			},
			"no parts": func() *http.Request {
				_, c := multipartBody(t, "x", nil)
				req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", strings.NewReader(""))
				req.Header.Set("Content-Type", c)
				return req
			},
			"empty part": func() *http.Request {
				b, c := multipartBody(t, "x", nil)
				req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", bytes.NewReader(b))
				req.Header.Set("Content-Type", c)
				return req
			},
		} {
			req := mk()
			req.Header.Set("X-NuGet-ApiKey", "kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d, want 400 (body: %s)", name, rec.Code, rec.Body.String())
			}
		}
	})
}

// Both spellings of the push URL are served directly, never redirected, since
// a redirect makes the client send the body twice.
func TestPushPathWithAndWithoutTrailingSlash(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for i, path := range []string{"/v3/push", "/v3/push/"} {
			body, ct := multipartBody(t, "package", simple(t, "Acme.Widgets", []string{"1.0.0", "2.0.0"}[i]))
			req := httptest.NewRequest(http.MethodPut, hostedURL+path, bytes.NewReader(body))
			req.Header.Set("Content-Type", ct)
			req.Header.Set("X-NuGet-ApiKey", "kurra_test")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("PUT %s: status = %d, want 201 with no redirect (body: %s)", path, rec.Code, rec.Body.String())
			}
		}
	})
}

// Basic credentials work for a push too, after the client's challenge.
func TestPushWithBasicAuth(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		body, ct := multipartBody(t, "package", simple(t, "Acme.Widgets", "1.0.0"))
		req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", bytes.NewReader(body))
		req.Header.Set("Content-Type", ct)
		req.SetBasicAuth("x", "kurra_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		requireStatus(t, rec, http.StatusCreated)

		// An API key that disagrees with the Basic password is refused.
		req = httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", bytes.NewReader(body))
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-NuGet-ApiKey", "kurra_test")
		req.SetBasicAuth("x", "kurra_other")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		requireStatus(t, rec, http.StatusUnauthorized)
	})
}
