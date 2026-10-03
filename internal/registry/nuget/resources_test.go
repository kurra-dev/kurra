package nuget

import (
	"encoding/json"
	"strings"
	"testing"
)

const nugetOrgIndex = `{"version":"3.0.0","resources":[
 {"@id":"https://azuresearch-usnc.nuget.org/query","@type":"SearchQueryService"},
 {"@id":"https://azuresearch-usnc.nuget.org/query","@type":"SearchQueryService/3.5.0"},
 {"@id":"https://azuresearch-usnc.nuget.org/autocomplete","@type":"SearchAutocompleteService"},
 {"@id":"https://api.nuget.org/v3/registration5-semver1/","@type":"RegistrationsBaseUrl"},
 {"@id":"https://api.nuget.org/v3/registration5-gz-semver1/","@type":"RegistrationsBaseUrl/3.4.0"},
 {"@id":"https://api.nuget.org/v3/registration5-gz-semver2/","@type":"RegistrationsBaseUrl/3.6.0"},
 {"@id":"https://api.nuget.org/v3-flatcontainer","@type":"PackageBaseAddress/3.0.0"},
 {"@id":"https://www.nuget.org/api/v2/package","@type":"PackagePublish/2.0.0"},
 {"@id":"https://api.nuget.org/v3-index/repository-signatures/5.0.0/index.json","@type":"RepositorySignatures/5.0.0"},
 {"@id":"https://api.nuget.org/v3/catalog0/index.json","@type":"Catalog/3.0.0"}]}`

func TestParseServiceIndex(t *testing.T) {
	res, err := ParseServiceIndex([]byte(nugetOrgIndex))
	if err != nil {
		t.Fatal(err)
	}
	if res.PackageBase != "https://api.nuget.org/v3-flatcontainer/" {
		t.Errorf("PackageBase = %q (a trailing slash is added)", res.PackageBase)
	}
	if res.Registration != "https://api.nuget.org/v3/registration5-semver1/" {
		t.Errorf("Registration = %q, want the plain hive over the gzipped one", res.Registration)
	}
	if res.RegistrationSemVer2 != "https://api.nuget.org/v3/registration5-gz-semver2/" {
		t.Errorf("RegistrationSemVer2 = %q", res.RegistrationSemVer2)
	}
	if res.Search != "https://azuresearch-usnc.nuget.org/query" || res.Autocomplete != "https://azuresearch-usnc.nuget.org/autocomplete" {
		t.Errorf("search = %q, autocomplete = %q", res.Search, res.Autocomplete)
	}
	if len(res.Hives) != 3 || !res.Hives[2].SemVer2 || res.Hives[0].SemVer2 {
		t.Errorf("Hives = %+v", res.Hives)
	}
}

// The newest typed resource wins, and entries with a URL that cannot be used
// are skipped, not trusted.
func TestParseServiceIndex_PicksAndSkips(t *testing.T) {
	res, err := ParseServiceIndex([]byte(`{"resources":[
	 {"@id":"ftp://example.org/flat/","@type":"PackageBaseAddress/3.0.0"},
	 {"@id":"https://user:pw@example.org/flat/","@type":"PackageBaseAddress/3.0.0"},
	 {"@id":"/relative/","@type":"PackageBaseAddress/3.0.0"},
	 {"@id":"https://example.org/flat/","@type":"packagebaseaddress/3.0.0"},
	 {"@id":"https://example.org/reg-beta/","@type":"RegistrationsBaseUrl/3.0.0-beta"},
	 {"@id":"https://example.org/reg-rc/","@type":"RegistrationsBaseUrl/3.0.0-rc"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.PackageBase != "https://example.org/flat/" {
		t.Errorf("PackageBase = %q", res.PackageBase)
	}
	if res.Registration != "https://example.org/reg-rc/" {
		t.Errorf("Registration = %q", res.Registration)
	}
	if res.Search != "" || res.Autocomplete != "" || res.RegistrationSemVer2 != "" {
		t.Errorf("resources the index lacks are set: %+v", res)
	}
}

func TestParseServiceIndex_Errors(t *testing.T) {
	for name, body := range map[string]string{
		"not json":     `<html>`,
		"no resources": `{"version":"3.0.0"}`,
		"map":          `{"resources":{}}`,
		"no flat":      `{"resources":[{"@id":"https://example.org/q","@type":"SearchQueryService"}]}`,
	} {
		if _, err := ParseServiceIndex([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestServiceIndex_ListsOnlyWhatIsServed(t *testing.T) {
	res, err := ParseServiceIndex([]byte(nugetOrgIndex))
	if err != nil {
		t.Fatal(err)
	}
	body, err := ServiceIndex(res, "https://kurra.example/nuget/nuget-org")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"nuget.org", "PackagePublish", "RepositorySignatures", "Catalog"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("service index contains %q: %s", banned, body)
		}
	}
	var doc struct {
		Version   string
		Resources []struct {
			ID   string `json:"@id"`
			Type string `json:"@type"`
		}
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != "3.0.0" || len(doc.Resources) != 13 {
		t.Fatalf("version %q with %d resources: %s", doc.Version, len(doc.Resources), body)
	}

	// An upstream with nothing but a flat container is mirrored as that.
	only, _ := ServiceIndex(Resources{PackageBase: "https://x/flat/"}, "https://kurra.example/nuget/x")
	if strings.Count(string(only), `"@type"`) != 1 {
		t.Fatalf("service index = %s", only)
	}
}
