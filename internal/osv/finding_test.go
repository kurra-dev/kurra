package osv

import (
	"encoding/json"
	"testing"
)

func TestFindingOf(t *testing.T) {
	rec := func(eco, db string) AffectedRecord {
		r := AffectedRecord{DatabaseSpecific: json.RawMessage(db)}
		r.Affected.EcosystemSpecific = json.RawMessage(eco)
		return r
	}
	for _, tc := range []struct {
		name string
		rec  AffectedRecord
		want Finding
	}{
		{"a bundled resource, medium", rec(`{"resource":"Mojo::Base","range_state":"affected"}`, `{"source":"matched","confidence":"medium"}`),
			Finding{Component: "Mojo::Base", Confidence: "medium"}},
		{"the formula itself", rec(`{"fix":"patch"}`, `{"confidence":"high"}`), Finding{Confidence: "high"}},
		{"an unknown confidence", rec(`{}`, `{"confidence":"certain"}`), Finding{}},
		{"none stated", rec(``, ``), Finding{}},
		{"not objects", rec(`[1]`, `"x"`), Finding{}},
	} {
		if got := FindingOf(tc.rec); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
