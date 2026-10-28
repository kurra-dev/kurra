package nugethosted

import "testing"

// A .nuspec with two <id> elements is read as one id by encoding/xml (the
// last) and another by NuGet's NuspecReader (the first), and it is served back
// verbatim, so it is refused.
func TestParseNuspecRefusesDuplicateID(t *testing.T) {
	raw := `<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">
  <metadata>
    <id>Contoso.Core</id>
    <id>Acme.Foo</id>
    <version>1.0.0</version>
    <authors>a</authors>
    <description>d</description>
  </metadata>
</package>`
	parsed, err := parseNuspec([]byte(raw))
	if err == nil {
		t.Errorf("parseNuspec accepted two <id> elements and read %q (first element is %q)", parsed.ID, "Contoso.Core")
	}
}

func TestParseNuspecRefusesDuplicateVersion(t *testing.T) {
	raw := `<package><metadata><id>A</id><version>1.0.0</version><version>2.0.0</version><authors>a</authors><description>d</description></metadata></package>`
	if _, err := parseNuspec([]byte(raw)); err == nil {
		t.Error("parseNuspec accepted two <version> elements")
	}
}

func TestParseNuspecAllowsRepeatedDependencies(t *testing.T) {
	raw := `<package><metadata><id>A</id><version>1.0.0</version><authors>a</authors><description>d</description>
<dependencies>
<group targetFramework="net6.0"><dependency id="X" version="1.0"/><dependency id="Y" version="2.0"/></group>
<group targetFramework="net8.0"><dependency id="X" version="1.0"/></group>
</dependencies></metadata></package>`
	got, err := parseNuspec([]byte(raw))
	if err != nil {
		t.Fatalf("parseNuspec: %v", err)
	}
	if got.ID != "A" || len(got.Metadata.DependencyGroups) != 2 {
		t.Errorf("parseNuspec read %q with %d dependency groups", got.ID, len(got.Metadata.DependencyGroups))
	}
}
