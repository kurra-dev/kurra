package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

// An advisory names a package as its ecosystem's canonical spelling, and a
// mirror request spells it as the protocol does; FindAffecting must match
// them.
func TestStore_FindAffecting_MatchesTheRequestSpelling(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	suffix := runSuffix
	for _, tc := range []struct{ osvEcosystem, ecosystem, advisory, request string }{
		{"Go", "go", "github.com/Azure/sdk" + suffix, "github.com/!azure/sdk" + suffix},
		{"Go", "go", "github.com/Azure/own" + suffix, "github.com/Azure/own" + suffix},
		{"NuGet", "nuget", "Newtonsoft.Json" + suffix, "newtonsoft.json" + suffix},
		{"PyPI", "pypi", "PyYAML_Ext" + suffix, "pyyaml-ext" + suffix},
	} {
		id := "GHSA-test-" + t.Name() + "-" + tc.ecosystem
		v := osv.Vulnerability{
			ID: id, SchemaVersion: "1.6.0", Modified: time.Now().Truncate(time.Microsecond),
			Affected: []osv.Affected{{Package: osv.Package{Ecosystem: tc.osvEcosystem, Name: tc.advisory}, Versions: []string{"1.0.0"}}},
			Raw:      []byte(`{"id":"` + id + `"}`),
		}
		if err := store.Upsert(ctx, v); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		records, err := store.FindAffecting(ctx, tc.ecosystem, tc.request)
		if err != nil || len(records) != 1 || records[0].VulnerabilityID != id {
			t.Errorf("%s: FindAffecting(%q) = %+v, %v; want the advisory for %q", tc.ecosystem, tc.request, records, err, tc.advisory)
		}
	}
}
