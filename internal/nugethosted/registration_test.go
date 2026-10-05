package nugethosted_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type regLeaf struct {
	ID           string `json:"@id"`
	Type         string `json:"@type"`
	CatalogEntry struct {
		ID               string   `json:"@id"`
		Type             string   `json:"@type"`
		Authors          string   `json:"authors"`
		Description      string   `json:"description"`
		PackageID        string   `json:"id"`
		Listed           bool     `json:"listed"`
		PackageContent   string   `json:"packageContent"`
		Published        string   `json:"published"`
		Tags             []string `json:"tags"`
		Title            string   `json:"title"`
		Version          string   `json:"version"`
		DependencyGroups []struct {
			ID              string `json:"@id"`
			TargetFramework string `json:"targetFramework"`
			Dependencies    []struct {
				DependencyID string `json:"id"`
				Range        string `json:"range"`
				Registration string `json:"registration"`
			} `json:"dependencies"`
		} `json:"dependencyGroups"`
	} `json:"catalogEntry"`
	PackageContent string `json:"packageContent"`
	Registration   string `json:"registration"`
}

type regPage struct {
	ID     string    `json:"@id"`
	Count  int       `json:"count"`
	Items  []regLeaf `json:"items"`
	Lower  string    `json:"lower"`
	Upper  string    `json:"upper"`
	Parent string    `json:"parent"`
}

type regIndex struct {
	ID    string    `json:"@id"`
	Type  []string  `json:"@type"`
	Count int       `json:"count"`
	Items []regPage `json:"items"`
}

const regDeps = `<group targetFramework=".NETStandard2.0"><dependency id="Newtonsoft.Json" version="[13.0.1, 14.0.0)" /></group>` +
	`<group targetFramework="net8.0" />`

// Below 128 versions the index holds every version inline, with the catalog
// entry NuGet.Client reads: required fields, dependency groups and the URL of
// the package content.
func TestRegistrationIndexInline(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "1.0.0", title: "Widgets", tags: "widgets  tools", deps: regDeps}))
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0-rc1"))
		mustPush(t, router, simple(t, "Acme.Widgets", "1.5.0"))

		rec := get(router, hostedURL+"/v3/registration/acme.widgets/index.json")
		requireStatus(t, rec, http.StatusOK)
		idx := decode[regIndex](t, rec)
		if idx.ID != publicBase+hostedURL+"/v3/registration/acme.widgets/index.json" || idx.Count != 1 || len(idx.Items) != 1 {
			t.Fatalf("index = %+v", idx)
		}
		page := idx.Items[0]
		if page.Count != 3 || len(page.Items) != 3 || page.Lower != "1.0.0" || page.Upper != "2.0.0-rc1" {
			t.Fatalf("page = count %d, %d items, %s to %s; want 3 inline versions from 1.0.0 to 2.0.0-rc1", page.Count, len(page.Items), page.Lower, page.Upper)
		}
		var order []string
		for _, leaf := range page.Items {
			order = append(order, leaf.CatalogEntry.Version)
		}
		if strings.Join(order, ",") != "1.0.0,1.5.0,2.0.0-rc1" {
			t.Fatalf("items in order %v, want NuGet's version order", order)
		}

		first := page.Items[0]
		ce := first.CatalogEntry
		if ce.ID != first.ID || first.ID != publicBase+hostedURL+"/v3/registration/acme.widgets/1.0.0.json" {
			t.Errorf("catalogEntry @id = %q, leaf @id = %q; want the leaf URL for both", ce.ID, first.ID)
		}
		wantContent := publicBase + hostedURL + "/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"
		if ce.PackageContent != wantContent || first.PackageContent != wantContent {
			t.Errorf("packageContent = %q / %q, want %q", ce.PackageContent, first.PackageContent, wantContent)
		}
		if ce.PackageID != "Acme.Widgets" || ce.Authors != "Acme" || ce.Description != "A test package" || ce.Title != "Widgets" || !ce.Listed {
			t.Errorf("catalogEntry = %+v", ce)
		}
		if strings.Join(ce.Tags, ",") != "widgets,tools" {
			t.Errorf("tags = %v", ce.Tags)
		}
		if first.Registration != idx.ID || ce.Type != "PackageDetails" || first.Type != "Package" {
			t.Errorf("registration = %q, types %q / %q", first.Registration, ce.Type, first.Type)
		}
		if len(ce.DependencyGroups) != 2 || ce.DependencyGroups[0].TargetFramework != ".NETStandard2.0" || len(ce.DependencyGroups[0].Dependencies) != 1 {
			t.Fatalf("dependency groups = %+v", ce.DependencyGroups)
		}
		dep := ce.DependencyGroups[0].Dependencies[0]
		if dep.DependencyID != "Newtonsoft.Json" || dep.Range != "[13.0.1, 14.0.0)" || !strings.HasSuffix(dep.Registration, "/v3/registration/newtonsoft.json/index.json") {
			t.Errorf("dependency = %+v", dep)
		}
		if len(ce.DependencyGroups[1].Dependencies) != 0 || ce.DependencyGroups[1].TargetFramework != "net8.0" {
			t.Errorf("an empty dependency group was not kept: %+v", ce.DependencyGroups[1])
		}
	})
}

// From 128 versions the index lists pages of 64 without items, and each page
// is fetched on its own.
func TestRegistrationPaging(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		for i := 0; i < 130; i++ {
			mustPush(t, router, simple(t, "Many.Versions", fmt.Sprintf("1.0.%d", i)))
		}
		idx := decode[regIndex](t, get(router, hostedURL+"/v3/registration/many.versions/index.json"))
		if idx.Count != 3 || len(idx.Items) != 3 {
			t.Fatalf("%d pages, want 3 for 130 versions", len(idx.Items))
		}
		wantCounts := []int{64, 64, 2}
		for i, p := range idx.Items {
			if p.Count != wantCounts[i] || len(p.Items) != 0 {
				t.Errorf("page %d: count %d with %d inline items, want count %d and no items", i, p.Count, len(p.Items), wantCounts[i])
			}
			if p.Parent != idx.ID {
				t.Errorf("page %d parent = %q", i, p.Parent)
			}
		}
		if idx.Items[0].Lower != "1.0.0" || idx.Items[0].Upper != "1.0.63" || idx.Items[2].Lower != "1.0.128" || idx.Items[2].Upper != "1.0.129" {
			t.Fatalf("page bounds: %s-%s ... %s-%s", idx.Items[0].Lower, idx.Items[0].Upper, idx.Items[2].Lower, idx.Items[2].Upper)
		}

		// A page's @id is where the client fetches it from.
		pageURL := strings.TrimPrefix(idx.Items[1].ID, publicBase)
		page := decode[regPage](t, get(router, pageURL))
		if page.Count != 64 || len(page.Items) != 64 || page.Items[0].CatalogEntry.Version != "1.0.64" || page.Items[63].CatalogEntry.Version != "1.0.127" {
			t.Fatalf("page 2 = count %d, %d items from %s", page.Count, len(page.Items), page.Items[0].CatalogEntry.Version)
		}
		requireStatus(t, get(router, hostedURL+"/v3/registration/many.versions/page/9.0.0/9.0.9.json"), http.StatusNotFound)

		// Below the threshold again is inline: 127 versions is one page.
		for i := 0; i < 127; i++ {
			mustPush(t, router, simple(t, "Few.Versions", fmt.Sprintf("1.0.%d", i)))
		}
		few := decode[regIndex](t, get(router, hostedURL+"/v3/registration/few.versions/index.json"))
		if len(few.Items) != 1 || len(few.Items[0].Items) != 127 {
			t.Fatalf("127 versions: %d pages, %d inline items; want one inline page", len(few.Items), len(few.Items[0].Items))
		}
	})
}

// A leaf names its catalog entry and package content, and works for any
// spelling of the version.
func TestRegistrationLeaf(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		rec := get(router, hostedURL+"/v3/registration/ACME.widgets/1.0.0.json")
		requireStatus(t, rec, http.StatusOK)
		leaf := decode[struct {
			ID             string `json:"@id"`
			Type           string `json:"@type"`
			CatalogEntry   string `json:"catalogEntry"`
			Listed         bool   `json:"listed"`
			PackageContent string `json:"packageContent"`
			Published      string `json:"published"`
			Registration   string `json:"registration"`
		}](t, rec)
		if leaf.Type != "Package" || !leaf.Listed || leaf.CatalogEntry != leaf.ID || leaf.Published == "" || !strings.HasSuffix(leaf.Registration, "/index.json") {
			t.Fatalf("leaf = %+v", leaf)
		}
		requireStatus(t, get(router, hostedURL+"/v3/registration/acme.widgets/1.0.json"), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/v3/registration/acme.widgets/9.0.0.json"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3/registration/acme.widgets/nonsense"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3/registration/nobody/index.json"), http.StatusNotFound)
	})
}

// An unlisted version is marked unlisted and shows nuget.org's 1900 published
// date; a version removed from the registry's rows is gone.
func TestRegistrationUnlisted(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0"))
		requireStatus(t, request(router, http.MethodDelete, hostedURL+"/v3/push/acme.widgets/1.0.0", tokenAdmin, nil, nil), http.StatusNoContent)

		idx := decode[regIndex](t, get(router, hostedURL+"/v3/registration/acme.widgets/index.json"))
		items := idx.Items[0].Items
		if len(items) != 2 {
			t.Fatalf("%d versions in registration, want listed and unlisted both", len(items))
		}
		if items[0].CatalogEntry.Listed || items[0].CatalogEntry.Published != "1900-01-01T00:00:00+00:00" {
			t.Errorf("unlisted entry: listed = %v, published = %q", items[0].CatalogEntry.Listed, items[0].CatalogEntry.Published)
		}
		if !items[1].CatalogEntry.Listed || strings.HasPrefix(items[1].CatalogEntry.Published, "1900") {
			t.Errorf("listed entry: listed = %v, published = %q", items[1].CatalogEntry.Listed, items[1].CatalogEntry.Published)
		}
		leaf := get(router, hostedURL+"/v3/registration/acme.widgets/1.0.0.json")
		requireStatus(t, leaf, http.StatusOK)
		if !strings.Contains(leaf.Body.String(), `"listed":false`) {
			t.Errorf("the leaf of an unlisted version is not marked unlisted: %s", leaf.Body.String())
		}
	})
}

// The plain hive leaves out SemVer 2.0.0 packages; the semver2 hive has them
// all. A package is SemVer 2.0.0 by its version or by a dependency range.
func TestRegistrationSemVer2Hives(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0-beta.2"))
		mustPush(t, router, simple(t, "Acme.Widgets", "2.0.0+build"))
		mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "3.0.0",
			deps: `<group><dependency id="Other" version="[1.0.0-rc.1, 2.0.0)" /></group>`}))
		mustPush(t, router, buildNupkg(t, pkgOpts{id: "Acme.Widgets", version: "3.1.0",
			deps: `<group><dependency id="Other" version="[1.0.0-rc1, 2.0.0)" /></group>`}))

		keys := func(prefix string) string {
			rec := get(router, hostedURL+"/v3/"+prefix+"/acme.widgets/index.json")
			requireStatus(t, rec, http.StatusOK)
			var out []string
			for _, l := range decode[regIndex](t, rec).Items[0].Items {
				out = append(out, l.CatalogEntry.Version)
			}
			return strings.Join(out, ",")
		}
		if got := keys("registration"); got != "1.0.0,3.1.0" {
			t.Errorf("plain hive = %s, want only the SemVer 1.0.0 versions", got)
		}
		if got := keys("registration-semver2"); got != "1.0.0,2.0.0-beta.2,2.0.0,3.0.0,3.1.0" {
			t.Errorf("semver2 hive = %s, want every version", got)
		}
		requireStatus(t, get(router, hostedURL+"/v3/registration/acme.widgets/2.0.0-beta.2.json"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3/registration-semver2/acme.widgets/2.0.0-beta.2.json"), http.StatusOK)

		// A package whose only version is SemVer 2.0.0 is absent from the plain hive.
		mustPush(t, router, simple(t, "Only.Two", "1.0.0-a.b"))
		requireStatus(t, get(router, hostedURL+"/v3/registration/only.two/index.json"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3/registration-semver2/only.two/index.json"), http.StatusOK)
	})
}
