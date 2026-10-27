package nugethosted

import "testing"

// TestSecauditDuplicateNuspecIDDifferential parses a .nuspec with two <id>
// elements. encoding/xml keeps the last one; NuGet's NuspecReader reads the
// first element named id. The .nuspec is also served back verbatim, so clients
// parse the same bytes with their own rule.
func TestSecauditDuplicateNuspecIDDifferential(t *testing.T) {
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
		// Red until parseNuspec refuses a repeated id or version element.
		t.Errorf("parseNuspec accepted two <id> elements and read %q (first element is %q)", parsed.ID, "Contoso.Core")
	}
}
