//go:build enterprise

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func packagistServer(t *testing.T, docs map[string]string) *packagistLicenseFetcher {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if doc, ok := docs[r.URL.Path]; ok {
			_, _ = w.Write([]byte(doc))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	f := newPackagistLicenseFetcher(time.Second)
	f.baseURL = srv.URL
	return f
}

const monologDoc = `{"minified":"composer/2.0","packages":{"monolog/monolog":[
 {"name":"monolog/monolog","version":"3.0.0","version_normalized":"3.0.0.0","license":["MIT"]},
 {"version":"2.0.0","version_normalized":"2.0.0.0","license":["MIT","Apache-2.0"]}]}}`

func TestPackagistLicenseFetcher_ReadsTheLicensesOfAVersion(t *testing.T) {
	f := packagistServer(t, map[string]string{"/p2/monolog/monolog.json": monologDoc})
	for version, want := range map[string]string{"3.0.0": "MIT", "2.0.0": "MIT OR Apache-2.0"} {
		got, found, err := f.FetchLicense(context.Background(), "Monolog/Monolog", version)
		if err != nil || !found || got != want {
			t.Errorf("%s = %q, %v, %v, want %q", version, got, found, err, want)
		}
	}
}

// A branch is in the package's ~dev document.
func TestPackagistLicenseFetcher_FallsBackToTheDevDocument(t *testing.T) {
	f := packagistServer(t, map[string]string{
		"/p2/acme/lib.json":     `{"packages":{"acme/lib":[{"version":"1.0.0","license":["MIT"]}]}}`,
		"/p2/acme/lib~dev.json": `{"packages":{"acme/lib":[{"version":"dev-main","license":["GPL-3.0-only"]}]}}`,
	})
	got, found, err := f.FetchLicense(context.Background(), "acme/lib", "dev-main")
	if err != nil || !found || got != "GPL-3.0-only" {
		t.Errorf("dev-main = %q, %v, %v", got, found, err)
	}
}

func TestPackagistLicenseFetcher_NothingToEvaluateIsNotAnError(t *testing.T) {
	f := packagistServer(t, map[string]string{
		"/p2/acme/nolicense.json":  `{"packages":{"acme/nolicense":[{"version":"1.0.0"}]}}`,
		"/p2/monolog/monolog.json": monologDoc,
	})
	for name, version := range map[string]string{
		"acme/nolicense":  "1.0.0", // the version states no license
		"monolog/monolog": "9.9.9", // no such version
		"acme/unknown":    "1.0.0", // no such package
		"not-a-name":      "1.0.0", // not vendor/package
		"a/b/c":           "1.0.0",
	} {
		if got, found, err := f.FetchLicense(context.Background(), name, version); err != nil || found {
			t.Errorf("%s %s = %q, %v, %v, want nothing found and no error", name, version, got, found, err)
		}
	}
}

func TestPackagistLicenseFetcher_ADocumentThatIsNotJSONIsAnError(t *testing.T) {
	f := packagistServer(t, map[string]string{"/p2/acme/lib.json": "<html>"})
	if _, _, err := f.FetchLicense(context.Background(), "acme/lib", "1.0.0"); err == nil {
		t.Error("want an error for a package document that cannot be read")
	}
}

func TestDepsDevLicenseFetcher_RubyGems(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"licenses":["Apache-2.0"]}`))
	}))
	defer srv.Close()
	f := newDepsDevLicenseFetcher(depsDevSystemRubyGems, time.Second)
	f.baseURL = srv.URL
	got, found, err := f.FetchLicense(context.Background(), "rails", "7.1.0")
	if err != nil || !found || got != "Apache-2.0" {
		t.Fatalf("= %q, %v, %v", got, found, err)
	}
	if path != "/systems/RUBYGEMS/packages/rails/versions/7.1.0" {
		t.Errorf("asked deps.dev for %q", path)
	}
}
