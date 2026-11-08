package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

// A family with no kurra ecosystem is read by family and name, with or
// without a release, never through FindAffecting; a mapped family is never
// read by family, and a withdrawn record never at all.
func TestStore_FindAffectingInFamily(t *testing.T) {
	store := connectAndMigrate(t)
	ctx := context.Background()
	name := "glibc" + runSuffix
	now := time.Now().Truncate(time.Microsecond)
	put := func(id, ecosystem string, withdrawn bool) {
		t.Helper()
		v := osv.Vulnerability{
			ID: id + runSuffix, SchemaVersion: "1.6.0", Modified: now,
			Affected: []osv.Affected{{Package: osv.Package{Ecosystem: ecosystem, Name: name}, Versions: []string{"2.44-r14"}}},
			Raw:      []byte(`{"id":"` + id + runSuffix + `"}`),
		}
		if withdrawn {
			v.Withdrawn = now
		}
		if err := store.Upsert(ctx, v); err != nil {
			t.Fatalf("Upsert %s: %v", id, err)
		}
	}
	put("CGA-plain", "Wolfi", false)
	put("CGA-release", "Wolfi:rolling", false)
	put("CGA-gone", "Wolfi", true)
	put("CGA-other", "Chainguard", false)
	put("ALPINE-mapped", "Alpine:v3.20", false)

	got, err := store.FindAffectingInFamily(ctx, "Wolfi", name)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range got {
		ids[r.VulnerabilityID] = true
	}
	if len(got) != 2 || !ids["CGA-plain"+runSuffix] || !ids["CGA-release"+runSuffix] {
		t.Errorf("FindAffectingInFamily(Wolfi) = %v, want CGA-plain and CGA-release", ids)
	}

	if got, err := store.FindAffectingInFamily(ctx, "Alpine", name); err != nil || len(got) != 0 {
		t.Errorf("FindAffectingInFamily(Alpine) = %d records, %v; want none (a mapped family)", len(got), err)
	}
	if got, err := store.FindAffecting(ctx, "apk", name); err != nil || len(got) != 1 {
		t.Errorf("FindAffecting(apk) = %d records, %v; want only the Alpine one", len(got), err)
	}
}
