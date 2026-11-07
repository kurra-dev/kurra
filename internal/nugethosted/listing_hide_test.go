package nugethosted_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions of acme.blocky the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]bool
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if art.Name == "acme.blocky" && art.Version != "" && b.blocked[art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// A version the blocklist blocks is left out of the flat-container version
// list, which restore resolves a range from, and shows as unlisted and
// deprecated with the reason in the registration, from the moment it is
// blocked. Its download is still refused, and the validators move.
func TestDocuments_BlockedVersion(t *testing.T) {
	e := newEnv(t)
	bl := &versionBlocklist{blocked: map[string]bool{}}
	e.gateway.Blocklist = bl
	router := e.router()
	for _, v := range []string{"1.0.0", "1.1.0"} {
		mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Blocky", version: v}))
	}

	versions := func() ([]string, *http.Response) {
		t.Helper()
		rec := get(router, hostedURL+"/v3-flatcontainer/acme.blocky/index.json")
		if rec.Code != http.StatusOK {
			t.Fatalf("index.json = %d %s", rec.Code, rec.Body)
		}
		var doc struct{ Versions []string }
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.Versions, rec.Result()
	}

	got, res := versions()
	if strings.Join(got, ",") != "1.0.0,1.1.0" {
		t.Fatalf("versions = %v with nothing blocked", got)
	}
	if lm := res.Header.Get("Last-Modified"); lm != "" {
		t.Errorf("Last-Modified = %q with a blocklist configured", lm)
	}
	before := res.Header.Get("ETag")

	bl.mu.Lock()
	bl.blocked["1.1.0"] = true
	bl.mu.Unlock()
	got, res = versions()
	if strings.Join(got, ",") != "1.0.0" {
		t.Fatalf("versions = %v, want the blocked 1.1.0 left out", got)
	}
	if res.Header.Get("ETag") == before {
		t.Fatal("the ETag did not change with what is blocked")
	}

	rec := get(router, hostedURL+"/v3/registration/acme.blocky/index.json")
	if rec.Code != http.StatusOK {
		t.Fatalf("registration = %d %s", rec.Code, rec.Body)
	}
	var reg struct {
		Items []struct {
			Items []struct {
				CatalogEntry struct {
					Version     string
					Listed      bool
					Deprecation *struct {
						Reasons []string
						Message string
					}
				}
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reg); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, page := range reg.Items {
		for _, leaf := range page.Items {
			entry := leaf.CatalogEntry
			seen++
			switch entry.Version {
			case "1.1.0":
				if entry.Listed || entry.Deprecation == nil || !strings.Contains(entry.Deprecation.Message, "flagged by review") {
					t.Errorf("blocked 1.1.0 in the registration: listed %v, deprecation %+v", entry.Listed, entry.Deprecation)
				}
			case "1.0.0":
				if !entry.Listed || entry.Deprecation != nil {
					t.Errorf("1.0.0 in the registration: listed %v, deprecation %+v", entry.Listed, entry.Deprecation)
				}
			}
		}
	}
	if seen != 2 {
		t.Fatalf("registration lists %d versions, want both", seen)
	}

	if rec := get(router, hostedURL+"/v3-flatcontainer/acme.blocky/1.1.0/acme.blocky.1.1.0.nupkg"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("download of the blocked version = %d, want 451", rec.Code)
	}

	rec = get(router, hostedURL+"/v3/search?q=acme.blocky")
	var search struct {
		Data []struct {
			Version  string
			Versions []struct{ Version string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &search); err != nil || len(search.Data) != 1 {
		t.Fatalf("search = %d %s", rec.Code, rec.Body)
	}
	hit := search.Data[0]
	if hit.Version != "1.0.0" || len(hit.Versions) != 1 || hit.Versions[0].Version != "1.0.0" {
		t.Errorf("search shows %+v, want only 1.0.0 with 1.1.0 blocked", hit)
	}
}

// HostedBlocks answers for the whole ecosystem, as the enterprise blocklist
// does, for documents that list many packages.
func (b *versionBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	set := blockedSet{}
	for v := range b.blocked {
		set[v] = true
	}
	return set, nil
}

type blockedSet map[string]bool

func (s blockedSet) Blocked(name, version string) (policy.Verdict, bool) {
	if name != "acme.blocky" || !s[version] {
		return policy.Verdict{}, false
	}
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}}, true
}

func (s blockedSet) Fingerprint() string { return fmt.Sprint(map[string]bool(s)) }

// A package whose every version was removed is a 404 with a blocklist
// configured too, not a failed lookup.
func TestDocuments_AllVersionsRemovedWithBlocklist(t *testing.T) {
	e := newEnv(t)
	e.gateway.Blocklist = &versionBlocklist{blocked: map[string]bool{}}
	router := e.router()
	mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Gone", version: "1.0.0"}))
	e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"package": "Acme.Gone", "version": "1.0.0"})

	for _, path := range []string{"/v3-flatcontainer/acme.gone/index.json", "/v3/registration/acme.gone/index.json"} {
		if rec := get(router, hostedURL+path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", path, rec.Code, rec.Body)
		}
	}
}
