package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func nugetDenyEnv(t *testing.T, denied ...string) (*nugetMirrorEnv, *fakeMirrorDenier) {
	t.Helper()
	env := newNuGetMirrorEnv(t)
	den := &fakeMirrorDenier{}
	den.setDenied(denied...)
	env.deps.MirrorDenier = den
	return env, den
}

// The routes that name the denied package.
var nugetDeniedRoutes = []string{
	"/v3-flatcontainer/acme.secret/index.json",
	"/v3-flatcontainer/acme.secret/1.0.0/acme.secret.1.0.0.nupkg",
	"/v3-flatcontainer/acme.secret/1.0.0/acme.secret.nuspec",
	"/v3/registration/acme.secret/index.json",
	"/v3/registration/acme.secret/page/1.0.0/1.0.0.json",
	"/v3/registration/acme.secret/1.0.0.json",
	"/v3/registration-semver2/acme.secret/index.json",
	"/v3/registration-semver2/acme.secret/page/1.0.0/1.0.0.json",
	"/v3/registration-semver2/acme.secret/1.0.0.json",
}

// A denied id is a 404 with a plain-text reason on every route that names it
// (NuGet treats only a 404 as "not in this source", and fails the restore on
// any other status), also for HEAD, without any request to the upstream.
func TestNuGetMirrorDeny_RefusesEveryReadRouteWithA404(t *testing.T) {
	env, den := nugetDenyEnv(t, "acme.secret")

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, path := range nugetDeniedRoutes {
			rec := env.do(method, nugetA+path)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s: status = %d, want 404 (body: %s)", method, path, rec.Code, rec.Body.String())
			}
			if method == http.MethodHead {
				continue
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("GET %s: Content-Type = %q, want plain text", path, ct)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "reserved by a hosted registry") {
				t.Fatalf("GET %s: body %q does not say the package is reserved", path, body)
			}
			if strings.Contains(body, "t1") || strings.Contains(body, "mirror-a") {
				t.Fatalf("GET %s: body %q names a tenant or registry", path, body)
			}
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("a denied package reached the upstream %d times", env.a.totalHits())
	}

	// The lookup is tenant-scoped, made for nuget with the lowercase id and
	// the registry's addressing.
	if len(den.calls) == 0 {
		t.Fatal("no deny lookup was made")
	}
	for _, c := range den.calls {
		if c.tenantID != "t1" || c.ecosystem != string(registries.NuGet) || c.name != "acme.secret" || c.addressing != registries.AddressingPath {
			t.Fatalf("deny lookup = %+v", c)
		}
	}
}

// The id is compared lowercase however the request spells it.
func TestNuGetMirrorDeny_FoldsCase(t *testing.T) {
	env, den := nugetDenyEnv(t, "acme.secret")
	for _, path := range []string{
		"/v3-flatcontainer/Acme.Secret/index.json",
		"/v3-flatcontainer/ACME.SECRET/1.0.0/Acme.Secret.1.0.0.nupkg",
		"/v3/registration/Acme.Secret/index.json",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	for _, c := range den.calls {
		if c.name != "acme.secret" {
			t.Fatalf("deny lookup for %q, want the lowercase id", c.name)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
}

// A denied id's package cannot be fetched through another id's path: the
// file name is bound to the path.
func TestNuGetMirrorDeny_BindsTheFileNameToThePath(t *testing.T) {
	env, _ := nugetDenyEnv(t, "acme.secret")
	for _, path := range []string{
		"/v3-flatcontainer/other.pkg/2.0.0/acme.secret.1.0.0.nupkg",
		"/v3-flatcontainer/other.pkg/1.0.0/acme.secret.1.0.0.nupkg",
		"/v3-flatcontainer/other.pkg/2.0.0/acme.secret.nuspec",
		"/v3-flatcontainer/acme.secret/1.0.0/other.pkg.1.0.0.nupkg",
	} {
		if rec := env.get(nugetA + path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream", env.a.totalHits())
	}
	// The other package is served by its own path.
	if rec := env.get(nugetA + "/v3-flatcontainer/other.pkg/2.0.0/other.pkg.2.0.0.nupkg"); rec.Code != http.StatusOK {
		t.Fatalf("other.pkg: status = %d", rec.Code)
	}
}

// Content cached before the id was reserved is not served afterwards, nor is
// a stale document, and both are served again once the denial is lifted.
func TestNuGetMirrorDeny_BlocksCachedContent(t *testing.T) {
	env, den := nugetDenyEnv(t)
	pkg := nugetA + "/v3-flatcontainer/acme.secret/1.0.0/acme.secret.1.0.0.nupkg"
	versions := nugetA + "/v3-flatcontainer/acme.secret/index.json"
	registration := nugetA + "/v3/registration/acme.secret/index.json"
	for _, path := range []string{pkg, versions, registration} {
		if rec := env.get(path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", path, rec.Code)
		}
	}
	env.a.feed.Close()
	env.a.alt.Close()

	den.setDenied("acme.secret")
	for _, path := range []string{pkg, versions, registration} {
		if rec := env.get(path); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s while denied: status = %d, want 404", path, rec.Code)
		}
	}
	den.setDenied()
	if rec := env.get(pkg); rec.Code != http.StatusOK {
		t.Fatalf("package after release: status = %d, want the cached copy", rec.Code)
	}
	for _, path := range []string{versions, registration} {
		if rec := env.get(path); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
			t.Fatalf("GET %s after release: status = %d, want the stale copy", path, rec.Code)
		}
	}
}

// With the upstream down, an id that is not denied is still served stale
// while a denied one is refused.
func TestNuGetMirrorDeny_StaleStillServedForOtherIDs(t *testing.T) {
	env, _ := nugetDenyEnv(t, "acme.secret")
	for _, id := range []string{"other.pkg", "acme.secret"} {
		env.deps.MirrorDenier.(*fakeMirrorDenier).setDenied()
		if rec := env.get(nugetA + "/v3-flatcontainer/" + id + "/index.json"); rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", id, rec.Code)
		}
	}
	env.deps.MirrorDenier.(*fakeMirrorDenier).setDenied("acme.secret")
	env.a.feed.Close()

	if rec := env.get(nugetA + "/v3-flatcontainer/other.pkg/index.json"); rec.Code != http.StatusOK || rec.Header().Get("X-Kurra-Stale") != "true" {
		t.Fatalf("other.pkg: status = %d, want a stale 200", rec.Code)
	}
	if rec := env.get(nugetA + "/v3-flatcontainer/acme.secret/index.json"); rec.Code != http.StatusNotFound {
		t.Fatalf("acme.secret: status = %d, want 404", rec.Code)
	}
}

// A failed lookup refuses (502) instead of serving an id that might be hosted
// here, without a request to the upstream.
func TestNuGetMirrorDeny_LookupFailureIs502(t *testing.T) {
	env, den := nugetDenyEnv(t)
	den.err = errors.New("db down")
	for _, path := range nugetDeniedRoutes {
		if rec := env.get(nugetA + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream after a failed lookup", env.a.totalHits())
	}
}

// failingDenier is a MirrorDenier with the bulk filter whose lookups all fail.
type failingDenier struct{}

func (failingDenier) MirrorDenied(context.Context, string, ecosystem.Ecosystem, string, registries.Addressing) (reservations.Denial, error) {
	return reservations.Denial{}, errors.New("db down")
}

func (failingDenier) MirrorDenyFilter(context.Context, string, ecosystem.Ecosystem, registries.Addressing) (func(string) bool, error) {
	return nil, errors.New("db down")
}

// Search and autocomplete are a 502 when the lookup fails, before the
// upstream is asked, and also with a denier that has no bulk filter.
func TestNuGetMirrorDeny_SearchLookupFailureIs502(t *testing.T) {
	paths := []string{"/v3/search?q=x", "/v3/autocomplete?q=x", "/v3/autocomplete?id=acme.secret"}
	env := newNuGetMirrorEnv(t)
	env.deps.MirrorDenier = failingDenier{}
	for _, path := range paths {
		if rec := env.get(nugetA + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("GET %s: status = %d, want 502", path, rec.Code)
		}
	}
	if env.a.totalHits() != 0 {
		t.Fatalf("%d requests reached the upstream after a failed lookup", env.a.totalHits())
	}

	env, den := nugetDenyEnv(t)
	den.err = errors.New("db down")
	for _, path := range paths {
		if rec := env.get(nugetA + path); rec.Code != http.StatusBadGateway {
			t.Fatalf("per-name denier, GET %s: status = %d, want 502", path, rec.Code)
		}
	}
}

// Search and autocomplete drop the rows of denied ids and reduce the count;
// a version lookup for a denied id lists nothing without asking the upstream.
func TestNuGetMirrorDeny_FiltersSearchRows(t *testing.T) {
	env, _ := nugetDenyEnv(t, "acme.secret")

	search := decodeNuGetJSON(t, env.get(nugetA+"/v3/search?q=x"))
	rows := search["data"].([]any)
	if len(rows) != 2 || search["totalHits"] != float64(2) {
		t.Fatalf("search = %v, want two rows and totalHits 2", search)
	}
	for _, r := range rows {
		if strings.EqualFold(r.(map[string]any)["id"].(string), "acme.secret") {
			t.Fatalf("a denied id is in the search result: %v", r)
		}
	}

	ids := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?q=x"))
	if got := ids["data"].([]any); len(got) != 2 || ids["totalHits"] != float64(2) {
		t.Fatalf("autocomplete = %v", ids)
	}

	hits := env.a.searchHits.Load()
	versions := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?id=Acme.Secret"))
	if got := versions["data"].([]any); len(got) != 0 || versions["totalHits"] != float64(0) {
		t.Fatalf("autocomplete by a denied id = %v, want nothing", versions)
	}
	if env.a.searchHits.Load() != hits {
		t.Fatal("a version lookup for a denied id reached the upstream")
	}
	other := decodeNuGetJSON(t, env.get(nugetA+"/v3/autocomplete?id=other.pkg"))
	if got := other["data"].([]any); len(got) != 1 {
		t.Fatalf("autocomplete by another id = %v", other)
	}
}

// A denier that offers the bulk filter is read once for a search, not once
// per row.
func TestNuGetMirrorDeny_SearchUsesTheBulkFilter(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	env.deps.MirrorDenier = &bulkDenier{denied: map[string]bool{"acme.secret": true}}
	rows := decodeNuGetJSON(t, env.get(nugetA+"/v3/search?q=x"))["data"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want the denied id dropped", rows)
	}
}

// The service index names no package, so a denial does not touch it.
func TestNuGetMirrorDeny_ServiceIndexIsNotDenied(t *testing.T) {
	env, _ := nugetDenyEnv(t, "acme.secret")
	if rec := env.get(nugetA + "/v3/index.json"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
