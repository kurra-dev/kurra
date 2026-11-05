package ecosystem

import (
	"slices"
	"strings"
	"testing"
)

// wantAll is the order delivery capability rows and the control coverage
// table follow, and the wire value of each ecosystem.
var wantAll = []string{
	"npm", "pypi", "maven", "nuget", "go", "cargo", "rubygems", "composer",
	"terraform", "apt", "rpm", "apk", "docker", "helm",
}

func TestAllIsTheCanonicalOrder(t *testing.T) {
	got := Names()
	if !slices.Equal(got, wantAll) {
		t.Fatalf("Names() = %v, want %v", got, wantAll)
	}
	if len(All) != len(wantAll) {
		t.Fatalf("len(All) = %d, want %d", len(All), len(wantAll))
	}
	for i, e := range All {
		if string(e) != wantAll[i] {
			t.Errorf("All[%d] = %q, want %q", i, e, wantAll[i])
		}
	}
}

func TestConstantsHoldTheWireValues(t *testing.T) {
	for _, tt := range []struct{ got, want string }{
		{string(NPM), "npm"}, {string(PyPI), "pypi"}, {string(Maven), "maven"}, {string(NuGet), "nuget"},
		{string(Go), "go"}, {string(Cargo), "cargo"}, {string(RubyGems), "rubygems"}, {string(Composer), "composer"},
		{string(Terraform), "terraform"}, {string(Apt), "apt"}, {string(RPM), "rpm"}, {string(Apk), "apk"},
		{string(Docker), "docker"}, {string(Helm), "helm"},
	} {
		if tt.got != tt.want {
			t.Errorf("constant = %q, want %q", tt.got, tt.want)
		}
	}
}

func TestNamesReturnsANewSlice(t *testing.T) {
	a := Names()
	a[0] = "changed"
	if b := Names(); b[0] != "npm" {
		t.Errorf("Names() shares storage between calls: %v", b)
	}
}

func TestParse(t *testing.T) {
	for _, s := range wantAll {
		e, ok := Parse(s)
		if !ok || string(e) != s {
			t.Errorf("Parse(%q) = %q, %v", s, e, ok)
		}
	}
	for _, s := range []string{"", "NPM", "Docker", " npm", "npm ", "oci", "pypi-published", "terraform-modules", "crates.io"} {
		if e, ok := Parse(s); ok || e != "" {
			t.Errorf("Parse(%q) = %q, %v; want unknown", s, e, ok)
		}
	}
}

func TestGetUnknown(t *testing.T) {
	if d, ok := Get("oci"); ok || d.ID != "" || d.OSVFamilies != nil {
		t.Errorf("Get(oci) = %+v, %v", d, ok)
	}
}

func TestDescriptorsFollowAll(t *testing.T) {
	ds := Descriptors()
	if len(ds) != len(All) {
		t.Fatalf("%d descriptors for %d ecosystems", len(ds), len(All))
	}
	for i, d := range ds {
		if d.ID != All[i] {
			t.Errorf("Descriptors()[%d].ID = %q, want %q", i, d.ID, All[i])
		}
		got, ok := Get(d.ID)
		if !ok || got.ID != d.ID || got.Hostname != d.Hostname || got.OSVIndexed != d.OSVIndexed ||
			got.HostedCapable != d.HostedCapable || !slices.Equal(got.OSVFamilies, d.OSVFamilies) {
			t.Errorf("Get(%q) = %+v, %v; want %+v", d.ID, got, ok, d)
		}
	}
}

func TestHostnameModes(t *testing.T) {
	want := map[Ecosystem]HostnameMode{
		Terraform: HostnameAlways,
		Docker:    HostnameAlways,
		Helm:      HostnamePerRegistry,
	}
	for _, e := range All {
		d, _ := Get(e)
		if d.Hostname != want[e] { // absent from want means HostnameNever
			t.Errorf("%s: Hostname = %v, want %v", e, d.Hostname, want[e])
		}
	}
	for m, s := range map[HostnameMode]string{HostnameNever: "never", HostnameAlways: "always", HostnamePerRegistry: "per_registry", 9: "unknown"} {
		if m.String() != s {
			t.Errorf("HostnameMode(%d).String() = %q, want %q", m, m.String(), s)
		}
	}
}

func TestHostedCapableFollowsTheTable(t *testing.T) {
	var want []Ecosystem
	for _, d := range Descriptors() {
		if d.HostedCapable {
			want = append(want, d.ID)
		}
	}
	if got := HostedCapable(); !slices.Equal(got, want) {
		t.Errorf("HostedCapable() = %v, want %v", got, want)
	}
	got := HostedCapable()
	got[0] = "changed"
	if HostedCapable()[0] != NPM {
		t.Error("HostedCapable() shares storage between calls")
	}
}

func TestDescriptorsAreCopies(t *testing.T) {
	d, _ := Get(RPM)
	d.OSVFamilies[0] = "changed"
	if again, _ := Get(RPM); again.OSVFamilies[0] != "AlmaLinux" {
		t.Errorf("Get shares OSVFamilies with the table: %v", again.OSVFamilies)
	}
	ds := Descriptors()
	ds[0].OSVFamilies[0] = "changed"
	ds[0].ID = "changed"
	if again, _ := Get(NPM); again.OSVFamilies[0] != "npm" || again.ID != NPM {
		t.Errorf("Descriptors shares storage with the table: %+v", again)
	}
}

func TestOSVFamilies(t *testing.T) {
	owner := map[string]Ecosystem{}
	for _, d := range Descriptors() {
		if !slices.IsSorted(d.OSVFamilies) {
			t.Errorf("%s: OSVFamilies %v are not sorted", d.ID, d.OSVFamilies)
		}
		for _, f := range d.OSVFamilies {
			if f == "" || strings.Contains(f, ":") {
				t.Errorf("%s: %q is not a bare OSV family name", d.ID, f)
			}
			if prev, dup := owner[f]; dup {
				t.Errorf("OSV family %q is listed under both %s and %s", f, prev, d.ID)
			}
			owner[f] = d.ID
		}
		if d.OSVIndexed && len(d.OSVFamilies) == 0 {
			t.Errorf("%s is OSV indexed but has no OSV family", d.ID)
		}
	}
	if d, _ := Get(NPM); d.OSVIndexed || len(d.OSVFamilies) != 1 {
		t.Errorf("npm: %+v; want one family and not indexed", d)
	}
	for _, e := range []Ecosystem{Terraform, Docker, Helm} {
		if d, _ := Get(e); len(d.OSVFamilies) != 0 || d.OSVIndexed {
			t.Errorf("%s: %+v; want no OSV mapping", e, d)
		}
	}
}
