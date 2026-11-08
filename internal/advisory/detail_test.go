package advisory

import (
	"encoding/json"
	"testing"
)

// An image advisory's packages keep the layer each one is in, and a package
// with none has none.
func TestRawAdvisory_ImagePackages(t *testing.T) {
	const raw = `{"id":"CVE-2026-1","packages":[
		{"purl":"pkg:deb/debian/libssl3@3.0.11-1","name":"libssl3","version":"3.0.11-1","fixed_in":"3.0.15-1","layer":"sha256:aaa"},
		{"purl":"pkg:deb/debian/zlib1g@1.2.13","name":"zlib1g","version":"1.2.13"}
	]}`
	var a RawAdvisory
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	got := a.ImagePackages()
	want := []ImagePackage{
		{Purl: "pkg:deb/debian/libssl3@3.0.11-1", Name: "libssl3", Version: "3.0.11-1", FixedIn: "3.0.15-1", Layer: "sha256:aaa"},
		{Purl: "pkg:deb/debian/zlib1g@1.2.13", Name: "zlib1g", Version: "1.2.13"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("ImagePackages = %+v; want %+v", got, want)
	}
	out, err := json.Marshal(got[1])
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"purl":"pkg:deb/debian/zlib1g@1.2.13","name":"zlib1g","version":"1.2.13"}` {
		t.Errorf("a package with no layer encodes as %s", out)
	}
}
