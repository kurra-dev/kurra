package nuget

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func sha512Of(content string) (b64, hexSum string) {
	sum := sha512.Sum512([]byte(content))
	return base64.StdEncoding.EncodeToString(sum[:]), hex.EncodeToString(sum[:])
}

// registrationWith is the registration index of package pkg listing version,
// whose catalog entry is at /catalog/<pkg>.<version>.json.
func registrationWith(pkg, version string) string {
	return fmt.Sprintf(`{"items":[{"items":[{"catalogEntry":{"@id":"http://HOST/catalog/%[1]s.%[2]s.json","version":%[2]q,"published":"2024-01-02T03:04:05Z"}}]}]}`, pkg, version)
}

func nupkg(pkg, version string) registry.Artifact {
	return registry.Artifact{Ecosystem: "nuget", Name: pkg, Version: version, Path: fmt.Sprintf("%[1]s/%[2]s/%[1]s.%[2]s.nupkg", pkg, version)}
}

func TestLooksUpDigest(t *testing.T) {
	a := New()
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want bool
	}{
		"a package":       {nupkg("newtonsoft.json", "13.0.3"), true},
		"upper case path": {registry.Artifact{Name: "x", Version: "1", Path: "1/x.1.NUPKG"}, true},
		"the nuspec":      {registry.Artifact{Name: "x", Version: "1", Path: "1/x.nuspec"}, false},
		"a document":      {registry.Artifact{Name: "x", Path: "index.json"}, false},
		"no version":      {registry.Artifact{Name: "x", Path: "1/x.1.nupkg"}, false},
		"a bad id":        {registry.Artifact{Name: "../x", Version: "1", Path: "1/x.1.nupkg"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := a.LooksUpDigest(tc.art); got != tc.want {
				t.Errorf("LooksUpDigest = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLookupDigests_ReadsThePackageHashOfTheCatalogEntry(t *testing.T) {
	b64, want := sha512Of("the package bytes")
	s := newRegServer(t, map[string]string{
		"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
		"/catalog/acme.lib.1.2.3.json": fmt.Sprintf(`{"packageHash":%q,"packageHashAlgorithm":"SHA512"}`, b64),
	}, http.StatusOK)
	sha256Hex, sha512Hex, err := s.adapter().LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil)
	if err != nil || sha256Hex != "" || sha512Hex != want {
		t.Fatalf("= %q, %q, %v, want the SHA-512 %s", sha256Hex, sha512Hex, err, want)
	}
}

// The version is matched as NuGet spells it in URLs.
func TestLookupDigests_MatchesTheVersionAsNuGetNormalisesIt(t *testing.T) {
	b64, want := sha512Of("x")
	s := newRegServer(t, map[string]string{
		"/reg/acme.lib/index.json":       registrationWith("acme.lib", "1.2.3.0"),
		"/catalog/acme.lib.1.2.3.0.json": fmt.Sprintf(`{"packageHash":%q,"packageHashAlgorithm":"SHA512"}`, b64),
	}, http.StatusOK)
	_, sha512Hex, err := s.adapter().LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil)
	if err != nil || sha512Hex != want {
		t.Fatalf("= %q, %v, want %s", sha512Hex, err, want)
	}
}

// A feed that cannot say has no digest: the package is served as before.
func TestLookupDigests_NothingStatedIsNotAnError(t *testing.T) {
	b64, _ := sha512Of("x")
	for name, docs := range map[string]map[string]string{
		"no registration for the package": {},
		"the version is not listed":       {"/reg/acme.lib/index.json": registrationWith("acme.lib", "9.9.9")},
		"no catalog entry for it": {
			"/reg/acme.lib/index.json": `{"items":[{"items":[{"catalogEntry":{"version":"1.2.3"}}]}]}`,
		},
		"the catalog entry is gone": {"/reg/acme.lib/index.json": registrationWith("acme.lib", "1.2.3")},
		"the entry states no hash": {
			"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
			"/catalog/acme.lib.1.2.3.json": `{"id":"acme.lib"}`,
		},
		"a hash that is not base64": {
			"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
			"/catalog/acme.lib.1.2.3.json": `{"packageHash":"***","packageHashAlgorithm":"SHA512"}`,
		},
		"an algorithm the cache does not verify": {
			"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
			"/catalog/acme.lib.1.2.3.json": fmt.Sprintf(`{"packageHash":%q,"packageHashAlgorithm":"MD5"}`, b64),
		},
		"a hash of the wrong length": {
			"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
			"/catalog/acme.lib.1.2.3.json": `{"packageHash":"AAAA","packageHashAlgorithm":"SHA512"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRegServer(t, docs, http.StatusOK)
			sha256Hex, sha512Hex, err := s.adapter().LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil)
			if err != nil || sha256Hex != "" || sha512Hex != "" {
				t.Errorf("= %q, %q, %v, want no digest and no error", sha256Hex, sha512Hex, err)
			}
		})
	}
}

func TestLookupDigests_AFeedWithNoRegistrationServiceHasNoDigest(t *testing.T) {
	srv := newRegServer(t, nil, http.StatusOK)
	a := &Adapter{Upstream: srv.URL + "/flat/", Client: srv.Client()} // a flat container and nothing else
	if sha256Hex, sha512Hex, err := a.LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil); err != nil || sha256Hex != "" || sha512Hex != "" {
		t.Errorf("= %q, %q, %v, want no digest and no error", sha256Hex, sha512Hex, err)
	}
}

// A lookup that could not be made is an error, so a package is not stored
// unchecked because the feed was failing when it was asked for.
func TestLookupDigests_AFailingFeedIsAnError(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusBadGateway} {
		s := newRegServer(t, nil, status)
		if _, _, err := s.adapter().LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil); err == nil {
			t.Errorf("status %d: want an error", status)
		}
	}

	b64, _ := sha512Of("x")
	s := newRegServer(t, map[string]string{
		"/reg/acme.lib/index.json":     registrationWith("acme.lib", "1.2.3"),
		"/catalog/acme.lib.1.2.3.json": fmt.Sprintf(`{"packageHash":%q,"packageHashAlgorithm":"SHA512"}`, b64),
	}, http.StatusOK)
	s.Server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/index.json" {
			_, _ = fmt.Fprintf(w, `{"version":"3.0.0","resources":[{"@id":"http://%s/reg/","@type":"RegistrationsBaseUrl/3.6.0"}]}`, r.Host)
			return
		}
		if r.URL.Path == "/reg/acme.lib/index.json" {
			_, _ = fmt.Fprint(w, `{"items":[{"items":[{"catalogEntry":{"@id":"http://`+r.Host+`/catalog/e.json","version":"1.2.3"}}]}]}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable) // the catalog is down
	})
	if _, _, err := s.adapter().LookupDigests(context.Background(), nupkg("acme.lib", "1.2.3"), nil); err == nil {
		t.Error("a catalog that is failing: want an error")
	}
}

// What the age check read is not read again for the digest.
func TestLookupDigests_SharesTheRegistrationWithTheAgeCheck(t *testing.T) {
	b64, _ := sha512Of("x")
	s := newRegServer(t, map[string]string{
		"/reg/shared.pkg/index.json":     registrationWith("shared.pkg", "1.0.0"),
		"/catalog/shared.pkg.1.0.0.json": fmt.Sprintf(`{"packageHash":%q,"packageHashAlgorithm":"SHA512"}`, b64),
	}, http.StatusOK)
	a := s.adapter()
	art := nupkg("shared.pkg", "1.0.0")
	if _, err := a.ReleaseTimes(context.Background(), art, nil); err != nil {
		t.Fatal(err)
	}
	before := s.regHits.Load()
	if _, _, err := a.LookupDigests(context.Background(), art, nil); err != nil {
		t.Fatal(err)
	}
	if n := s.regHits.Load() - before; n != 1 {
		t.Errorf("%d feed requests for the digest after the age check, want 1 (the catalog entry only)", n)
	}
}
