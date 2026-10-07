package nugethosted_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type searchDoc struct {
	TotalHits int `json:"totalHits"`
	Data      []struct {
		ID           string   `json:"@id"`
		Type         string   `json:"@type"`
		Registration string   `json:"registration"`
		PackageID    string   `json:"id"`
		Version      string   `json:"version"`
		Description  string   `json:"description"`
		Tags         []string `json:"tags"`
		Authors      []string `json:"authors"`
		Owners       []string `json:"owners"`
		Verified     bool     `json:"verified"`
		PackageTypes []struct {
			Name string `json:"name"`
		} `json:"packageTypes"`
		Versions []struct {
			Version string `json:"version"`
			ID      string `json:"@id"`
		} `json:"versions"`
	} `json:"data"`
}

func ids(doc searchDoc) string {
	var out []string
	for _, d := range doc.Data {
		out = append(out, d.PackageID)
	}
	return strings.Join(out, ",")
}

func seedSearch(t *testing.T, router http.Handler) {
	t.Helper()
	mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0", title: "Widget Toolkit", tags: "widgets ui"}))
	mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.1.0", title: "Widget Toolkit", tags: "widgets ui"}))
	mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0-beta1"))
	mustPush(t, router, simple(t, "Acme.Widgets", "3.0.0-rc.1"))
	mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Gadgets", version: "0.1.0", tags: "devices"}))
	mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Tool", version: "1.0.0", packageTypes: `<packageType name="DotnetTool" />`}))
}

func TestSearch(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)

		// An empty query returns every package, in id order.
		all := decode[searchDoc](t, get(router, hostedURL+"/v3/search"))
		if all.TotalHits != 3 || ids(all) != "Acme.Gadgets,Acme.Tool,Acme.Widgets" {
			t.Fatalf("empty query: %d hits %s", all.TotalHits, ids(all))
		}
		// The newest stable version is shown, with every version listed.
		var widgets = all.Data[2]
		if widgets.Version != "1.1.0" || len(widgets.Versions) != 2 || widgets.Versions[0].Version != "1.0.0" {
			t.Errorf("widgets = version %s, %d versions", widgets.Version, len(widgets.Versions))
		}
		if widgets.Type != "Package" || widgets.Registration != publicBase+hostedURL+"/v3/registration/acme.widgets/index.json" ||
			widgets.Versions[0].ID != publicBase+hostedURL+"/v3/registration/acme.widgets/1.0.0.json" {
			t.Errorf("widgets URLs = %+v", widgets)
		}
		if len(widgets.Authors) != 1 || widgets.Authors[0] != "Acme" || len(widgets.Tags) != 2 || widgets.Owners == nil || widgets.Verified {
			t.Errorf("widgets = %+v", widgets)
		}
		// packageTypes is required by SearchQueryService/3.5.0: at least one.
		for _, d := range all.Data {
			if len(d.PackageTypes) == 0 {
				t.Errorf("%s has no packageTypes", d.PackageID)
			}
		}
		if all.Data[1].PackageTypes[0].Name != "DotnetTool" || all.Data[0].PackageTypes[0].Name != "Dependency" {
			t.Errorf("package types = %+v / %+v", all.Data[1].PackageTypes, all.Data[0].PackageTypes)
		}

		for q, want := range map[string]string{
			"widgets":           "Acme.Widgets",
			"WIDGET":            "Acme.Widgets",
			"toolkit":           "Acme.Widgets",
			"devices":           "Acme.Gadgets",
			"acme":              "Acme.Gadgets,Acme.Tool,Acme.Widgets",
			"acme ui":           "Acme.Widgets",
			"nothing-like-this": "",
			"100%":              "",
			"a_c":               "",
		} {
			if got := ids(decode[searchDoc](t, get(router, hostedURL+"/v3/search?q="+url.QueryEscape(q)))); got != want {
				t.Errorf("q=%q: %q, want %q", q, got, want)
			}
		}

		// prerelease=true shows the newest version of any kind.
		pre := decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=widgets&prerelease=false"))
		if pre.Data[0].Version != "1.1.0" {
			t.Errorf("prerelease=false: %s", pre.Data[0].Version)
		}
		pre = decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=widgets&prerelease=true"))
		if pre.Data[0].Version != "2.0.0-beta1" || len(pre.Data[0].Versions) != 3 {
			t.Errorf("prerelease=true: version %s with %d versions, want 2.0.0-beta1 and 3 (3.0.0-rc.1 is SemVer 2.0.0 and needs semVerLevel)", pre.Data[0].Version, len(pre.Data[0].Versions))
		}
	})
}

// A SemVer 2.0.0 version is shown only when the client says it can read it.
func TestSearchSemVerLevel(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)
		doc := decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=widgets&prerelease=true"))
		if doc.Data[0].Version != "2.0.0-beta1" || len(doc.Data[0].Versions) != 3 {
			t.Errorf("without semVerLevel: %s with %d versions, want the SemVer 1.0.0 versions only", doc.Data[0].Version, len(doc.Data[0].Versions))
		}
		doc = decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=widgets&prerelease=true&semVerLevel=2.0.0"))
		if doc.Data[0].Version != "3.0.0-rc.1" || len(doc.Data[0].Versions) != 4 {
			t.Errorf("with semVerLevel=2.0.0: %s, %d versions", doc.Data[0].Version, len(doc.Data[0].Versions))
		}
	})
}

func TestSearchPackageTypeFilter(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)
		if got := ids(decode[searchDoc](t, get(router, hostedURL+"/v3/search?packageType=DotnetTool"))); got != "Acme.Tool" {
			t.Errorf("packageType=DotnetTool: %q", got)
		}
		if got := ids(decode[searchDoc](t, get(router, hostedURL+"/v3/search?packageType=dependency"))); got != "Acme.Gadgets,Acme.Widgets" {
			t.Errorf("packageType=dependency: %q", got)
		}
	})
}

func TestSearchPaging(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)
		doc := decode[searchDoc](t, get(router, hostedURL+"/v3/search?skip=1&take=1"))
		if doc.TotalHits != 3 || ids(doc) != "Acme.Tool" {
			t.Errorf("skip=1&take=1: %d hits %q", doc.TotalHits, ids(doc))
		}
		doc = decode[searchDoc](t, get(router, hostedURL+"/v3/search?skip=99"))
		if doc.TotalHits != 3 || len(doc.Data) != 0 {
			t.Errorf("skip past the end: %d hits, %d results", doc.TotalHits, len(doc.Data))
		}
		// Bad paging falls back to the defaults, huge values are clamped.
		for _, q := range []string{"skip=-4&take=0", "skip=abc&take=xyz", "skip=999999&take=999999"} {
			requireStatus(t, get(router, hostedURL+"/v3/search?"+q), http.StatusOK)
		}
		many := 25
		for i := 0; i < many; i++ {
			mustPush(t, router, simple(t, fmt.Sprintf("Paged.P%02d", i), "1.0.0"))
		}
		doc = decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=paged"))
		if doc.TotalHits != many || len(doc.Data) != 20 {
			t.Errorf("default take: %d hits, %d results, want %d and 20", doc.TotalHits, len(doc.Data), many)
		}
	})
}

// An unlisted version never appears, and neither does a package with only
// unlisted versions; relisting brings it back.
func TestSearchOmitsUnlisted(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.1.0", tokenAdmin, nil, nil), http.StatusNoContent)
		doc := decode[searchDoc](t, get(router, hostedURL+"/v3/search?q=widgets"))
		if doc.Data[0].Version != "1.0.0" || len(doc.Data[0].Versions) != 1 {
			t.Errorf("after unlisting 1.1.0: %s with %d versions", doc.Data[0].Version, len(doc.Data[0].Versions))
		}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.gadgets/0.1.0", tokenAdmin, nil, nil), http.StatusNoContent)
		if got := ids(decode[searchDoc](t, get(router, hostedURL+"/v3/search"))); got != "Acme.Tool,Acme.Widgets" {
			t.Errorf("a package with only unlisted versions is searchable: %q", got)
		}
		requireStatus(t, request(router, http.MethodPost, hostedURL+"/v3/push/acme.gadgets/0.1.0", tokenAdmin, nil, nil), http.StatusOK)
		if got := ids(decode[searchDoc](t, get(router, hostedURL+"/v3/search"))); got != "Acme.Gadgets,Acme.Tool,Acme.Widgets" {
			t.Errorf("a relisted package is not searchable: %q", got)
		}
	})
}

type autocompleteDoc struct {
	TotalHits int      `json:"totalHits"`
	Data      []string `json:"data"`
}

func TestAutocomplete(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		seedSearch(t, router)

		doc := decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?q=acme.w"))
		if doc.TotalHits != 1 || strings.Join(doc.Data, ",") != "Acme.Widgets" {
			t.Errorf("q=acme.w: %+v", doc)
		}
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete"))
		if strings.Join(doc.Data, ",") != "Acme.Gadgets,Acme.Tool,Acme.Widgets" {
			t.Errorf("no q: %+v", doc)
		}

		// Versions of one package, listed ones only, prereleases on request.
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?id=ACME.widgets"))
		if strings.Join(doc.Data, ",") != "1.0.0,1.1.0" {
			t.Errorf("id=ACME.widgets: %+v", doc)
		}
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?id=acme.widgets&prerelease=true&semVerLevel=2.0.0"))
		if strings.Join(doc.Data, ",") != "1.0.0,1.1.0,2.0.0-beta1,3.0.0-rc.1" {
			t.Errorf("with prereleases: %+v", doc)
		}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusNoContent)
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?id=acme.widgets"))
		if strings.Join(doc.Data, ",") != "1.1.0" {
			t.Errorf("an unlisted version is offered: %+v", doc)
		}
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?id=nobody"))
		if doc.TotalHits != 0 || len(doc.Data) != 0 {
			t.Errorf("id=nobody: %+v", doc)
		}
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.gadgets/0.1.0", tokenAdmin, nil, nil), http.StatusNoContent)
		doc = decode[autocompleteDoc](t, get(router, hostedURL+"/v3/autocomplete?q=gadgets"))
		if doc.TotalHits != 0 {
			t.Errorf("a package with only unlisted versions is offered: %+v", doc)
		}
	})
}
