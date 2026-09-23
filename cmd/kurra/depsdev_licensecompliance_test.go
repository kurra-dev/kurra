//go:build enterprise

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// TestDepsDevLicenseFetcher_MultiLicense_ORJoined proves multiple
// licenses (e.g. a dual-licensed package) are joined with " OR " into
// one SPDX expression string — matching parseNPMLicense's own "npm's
// licenses[] array → OR-joined expression" precedent.
func TestDepsDevLicenseFetcher_MultiLicense_ORJoined(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"licenses":["MIT","Apache-2.0"]}`))
	}))
	defer server.Close()

	f := newDepsDevLicenseFetcher(depsDevSystemCargo, time.Second)
	f.baseURL = server.URL

	license, found, err := f.FetchLicense(context.Background(), "widget", "1.2.3")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !found {
		t.Fatalf("expected found=true")
	}
	if license != "MIT OR Apache-2.0" {
		t.Fatalf("expected \"MIT OR Apache-2.0\", got %q", license)
	}
}

// TestDepsDevLicenseFetcher_NonStandard_FailsOpen proves the literal
// "non-standard" sentinel deps.dev returns for an unparseable license
// (confirmed live against a real PyPI response) is treated exactly like
// npm's existing "unknown license" fail-open path — found=false, not a
// literal SPDX identifier to validate/evaluate.
func TestDepsDevLicenseFetcher_NonStandard_FailsOpen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"licenses":["non-standard"]}`))
	}))
	defer server.Close()

	f := newDepsDevLicenseFetcher(depsDevSystemPyPI, time.Second)
	f.baseURL = server.URL

	license, found, err := f.FetchLicense(context.Background(), "some-package", "0.0.1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for a \"non-standard\" license, got license=%q", license)
	}
}

// TestDepsDevLicenseFetcher_NotFound_FailsOpenNoError proves a non-200
// response (package/version not found, deps.dev outage) resolves to
// found=false, err=nil — not a hard error, matching
// npmLicenseFetcher.FetchLicense's own posture.
func TestDepsDevLicenseFetcher_NotFound_FailsOpenNoError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	f := newDepsDevLicenseFetcher(depsDevSystemMaven, time.Second)
	f.baseURL = server.URL

	license, found, err := f.FetchLicense(context.Background(), "com.example:doesnotexist", "9.9.9")
	if err != nil {
		t.Fatalf("expected no error on a 404, got %v", err)
	}
	if found {
		t.Fatalf("expected found=false on a 404, got license=%q", license)
	}
}

// TestDepsDevLicenseFetcher_TransportError_Propagates proves a genuine
// network/timeout error propagates as err, same as npm's fetcher.
func TestDepsDevLicenseFetcher_TransportError_Propagates(t *testing.T) {
	f := newDepsDevLicenseFetcher(depsDevSystemNuGet, time.Second)
	// No server listening on this URL — a connection error, not a
	// non-200 response.
	f.baseURL = "http://127.0.0.1:1"

	_, _, err := f.FetchLicense(context.Background(), "Widget", "1.0.0")
	if err == nil {
		t.Fatalf("expected a transport error to propagate")
	}
}

// TestDepsDevLicenseFetcher_URLConstruction proves the request URL is
// built as
// {base}/systems/{system}/packages/{url.PathEscape(name)}/versions/{url.PathEscape(version)}
// — exercising both a Maven-shaped name (containing ":") and a
// Go-module-shaped name (containing "/"), not just a simple name, so the
// escaping itself is actually tested.
func TestDepsDevLicenseFetcher_URLConstruction(t *testing.T) {
	cases := []struct {
		name     string
		system   depsDevSystem
		pkgName  string
		version  string
		wantPath string
	}{
		{
			name:     "simple pypi name",
			system:   depsDevSystemPyPI,
			pkgName:  "requests",
			version:  "2.32.3",
			wantPath: "/systems/PYPI/packages/requests/versions/2.32.3",
		},
		{
			name:     "maven groupId:artifactId",
			system:   depsDevSystemMaven,
			pkgName:  "com.google.guava:guava",
			version:  "33.3.1-jre",
			wantPath: "/systems/MAVEN/packages/" + url.PathEscape("com.google.guava:guava") + "/versions/33.3.1-jre",
		},
		{
			name:     "go module path with slashes",
			system:   depsDevSystemGo,
			pkgName:  "github.com/pkg/errors",
			version:  "v0.9.1",
			wantPath: "/systems/GO/packages/" + url.PathEscape("github.com/pkg/errors") + "/versions/v0.9.1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.EscapedPath()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"licenses":["MIT"]}`))
			}))
			defer server.Close()

			f := newDepsDevLicenseFetcher(tc.system, time.Second)
			f.baseURL = server.URL

			if _, _, err := f.FetchLicense(context.Background(), tc.pkgName, tc.version); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotPath != tc.wantPath {
				t.Fatalf("expected request path %q, got %q", tc.wantPath, gotPath)
			}
		})
	}
}

// TestDepsDevLicenseFetcher_EmptyLicenses_FailsOpen proves an empty
// licenses array (no license info at all) resolves the same way as the
// "non-standard" sentinel — found=false, not an error.
func TestDepsDevLicenseFetcher_EmptyLicenses_FailsOpen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"licenses":[]}`))
	}))
	defer server.Close()

	f := newDepsDevLicenseFetcher(depsDevSystemGo, time.Second)
	f.baseURL = server.URL

	license, found, err := f.FetchLicense(context.Background(), "github.com/example/widget", "v1.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for an empty licenses array, got license=%q", license)
	}
}

// TestDepsDevLicenseFetcher_MalformedJSON_Errors proves a malformed
// response body (a 200 that isn't valid JSON) surfaces as an error
// rather than being silently swallowed as "not found" — distinct from
// the non-200 case, which deliberately has no error.
func TestDepsDevLicenseFetcher_MalformedJSON_Errors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`not json`))
	}))
	defer server.Close()

	f := newDepsDevLicenseFetcher(depsDevSystemCargo, time.Second)
	f.baseURL = server.URL

	_, _, err := f.FetchLicense(context.Background(), "widget", "1.0.0")
	if err == nil {
		t.Fatalf("expected a decode error for malformed JSON")
	}
}
