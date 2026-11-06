package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

func brewVuln(id, formula string, modified time.Time, upstream ...string) osv.Vulnerability {
	return osv.Vulnerability{
		ID:               id,
		SchemaVersion:    "1.7.3",
		Summary:          "summary " + id,
		Upstream:         upstream,
		Modified:         modified,
		DatabaseSpecific: []byte(`{"source":"matched","confidence":"low"}`),
		Affected: []osv.Affected{{
			Package:           osv.Package{Ecosystem: "Homebrew", Name: formula},
			Ranges:            []osv.Range{{Type: "ECOSYSTEM", Events: []osv.Event{{Introduced: "0"}, {Fixed: "2.0"}}}},
			EcosystemSpecific: []byte(`{"resource":"bundled-lib"}`),
		}},
		Raw: []byte(`{"id":"` + id + `"}`),
	}
}

func TestWithdrawAbsent(t *testing.T) {
	store, _ := connectDB(t)
	ctx := context.Background()
	formula := fmt.Sprintf("wd%d", time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Second)
	keep, gone1, gone2 := "BREW-"+formula+"-1", "BREW-"+formula+"-2", "BREW-"+formula+"-3"
	npmID := "GHSA-" + formula
	if err := store.UpsertBatch(ctx, []osv.Vulnerability{
		brewVuln(keep, formula, now, "CVE-2026-1", "GHSA-aaaa-bbbb-cccc"),
		brewVuln(gone1, formula, now),
		brewVuln(gone2, formula, now),
		batchVuln(npmID, formula, now),
	}); err != nil {
		t.Fatal(err)
	}
	live := func() []string {
		t.Helper()
		recs, err := store.FindAffecting(ctx, "homebrew", formula)
		if err != nil {
			t.Fatal(err)
		}
		return idsOf(recs)
	}
	mods, err := store.ModifiedByID(ctx, "Homebrew")
	if err != nil {
		t.Fatal(err)
	}
	if !mods[keep].Equal(now) || !mods[gone2].Equal(now) {
		t.Errorf("ModifiedByID = %v for %s, %v for %s, want %v", mods[keep], keep, mods[gone2], gone2, now)
	}
	if _, ok := mods[npmID]; ok {
		t.Errorf("ModifiedByID(Homebrew) holds the npm record %s", npmID)
	}

	if _, err := store.WithdrawAbsent(ctx, "Homebrew", []string{keep}, now, 1); !errors.Is(err, osv.ErrTooManyWithdrawals) {
		t.Fatalf("over the cap: err = %v, want ErrTooManyWithdrawals", err)
	}
	if got := live(); len(got) != 3 {
		t.Fatalf("a refused withdrawal withdrew: live = %v", got)
	}
	n, err := store.WithdrawAbsent(ctx, "Homebrew", []string{keep}, now, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Errorf("withdrew %d, want at least the 2 absent", n)
	}
	if got, want := live(), []string{keep}; !slices.Equal(got, want) {
		t.Errorf("live = %v, want %v", got, want)
	}
	recs, err := store.FindAffecting(ctx, "npm", formula)
	if err != nil || len(recs) != 1 {
		t.Errorf("another family's record was withdrawn: %v, %v", recs, err)
	}
	recs, _ = store.FindAffecting(ctx, "homebrew", formula)
	if got, want := recs[0].Upstream, []string{"CVE-2026-1", "GHSA-aaaa-bbbb-cccc"}; !slices.Equal(got, want) {
		t.Errorf("upstream = %v, want %v", got, want)
	}
	// The record's own database_specific comes back beside the package's.
	if got := osv.FindingOf(recs[0]); got != (osv.Finding{Component: "bundled-lib", Confidence: "low"}) {
		t.Errorf("finding = %+v", got)
	}

	if err := store.UpsertBatch(ctx, []osv.Vulnerability{brewVuln(gone1, formula, now.Add(time.Minute))}); err != nil {
		t.Fatal(err)
	}
	if got, want := live(), []string{keep, gone1}; !slices.Equal(got, want) {
		t.Errorf("after the record came back: live = %v, want %v", got, want)
	}
	mods, err = store.ModifiedByID(ctx, "Homebrew")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mods[gone2]; ok {
		t.Errorf("ModifiedByID holds the withdrawn %s", gone2)
	}
}
