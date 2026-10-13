package composer

import (
	"reflect"
	"testing"
)

// A minified document, as Packagist serves it: each version after the first
// holds only what differs from the one before, and "__unset" removes a field.
const minifiedDoc = `{"minified":"composer/2.0","packages":{"acme/lib":[
 {"name":"acme/lib","version":"v3.0.0","version_normalized":"3.0.0.0","license":["MIT"]},
 {"version":"v2.0.0","version_normalized":"2.0.0.0"},
 {"version":"1.0.0","version_normalized":"1.0.0.0","license":["GPL-3.0-or-later","MIT"]},
 {"version":"0.9.0","version_normalized":"0.9.0.0","license":"__unset"}
]}}`

func TestLicenses(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		want          []string
		found         bool
	}{
		{"acme/lib", "v3.0.0", []string{"MIT"}, true},
		{"acme/lib", "3.0.0", []string{"MIT"}, true},                     // without the v
		{"acme/lib", "3.0.0.0", []string{"MIT"}, true},                   // normalized
		{"acme/lib", "v2.0.0", []string{"MIT"}, true},                    // inherited from the entry before it
		{"ACME/Lib", "1.0.0", []string{"GPL-3.0-or-later", "MIT"}, true}, // any case, and several
		{"acme/lib", "0.9.0", nil, false},                                // the license was unset
		{"acme/lib", "9.9.9", nil, false},                                // no such version
		{"other/pkg", "1.0.0", nil, false},                               // no such package
	} {
		got, found, err := Licenses([]byte(minifiedDoc), tc.name, tc.version)
		if err != nil {
			t.Fatal(err)
		}
		if found != tc.found || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Licenses(%q, %q) = %v, %v, want %v, %v", tc.name, tc.version, got, found, tc.want, tc.found)
		}
	}
}

func TestLicenses_ADocumentThatIsNotMinified(t *testing.T) {
	doc := `{"packages":{"a/b":[{"version":"1.0.0","license":"MIT"},{"version":"2.0.0","license":["Apache-2.0"]},{"version":"3.0.0"}]}}`
	for version, want := range map[string][]string{"1.0.0": {"MIT"}, "2.0.0": {"Apache-2.0"}, "3.0.0": nil} {
		got, found, err := Licenses([]byte(doc), "a/b", version)
		if err != nil || !reflect.DeepEqual(got, want) || found != (want != nil) {
			t.Errorf("Licenses(%q) = %v, %v, %v, want %v", version, got, found, err, want)
		}
	}
}

func TestLicenses_NotJSONIsAnError(t *testing.T) {
	if _, _, err := Licenses([]byte("<html>"), "a/b", "1.0.0"); err == nil {
		t.Error("want an error for a document that is not JSON")
	}
}
