package osv

import "testing"

func TestLookupName_OneFormForTheAdvisoryAndTheRequest(t *testing.T) {
	for _, tc := range []struct{ ecosystem, advisory, request string }{
		{"go", "github.com/Azure/azure-sdk-for-go/sdk/azidentity", "github.com/!azure/azure-sdk-for-go/sdk/azidentity"},
		{"go", "github.com/Azure/azure-sdk-for-go/sdk/azidentity", "github.com/Azure/azure-sdk-for-go/sdk/azidentity"},
		{"nuget", "Newtonsoft.Json", "newtonsoft.json"},
		{"pypi", "PyYAML", "pyyaml"},
		{"pypi", "zope.interface", "zope-interface"},
		{"npm", "lodash", "lodash"},
	} {
		if a, r := LookupName(tc.ecosystem, tc.advisory), LookupName(tc.ecosystem, tc.request); a != r {
			t.Errorf("%s: advisory %q -> %q, request %q -> %q", tc.ecosystem, tc.advisory, a, tc.request, r)
		}
	}
	if LookupName("rubygems", "Rack") == LookupName("rubygems", "rack") {
		t.Error("rubygems names are case-sensitive and must stay distinct")
	}
}
