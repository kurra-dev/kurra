package reservations

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func boolPtr(b bool) *bool { return &b }

func TestDecide(t *testing.T) {
	rs := []Reservation{
		{ID: "r1", Ecosystem: ecosystem.NPM, NormalizedPattern: "@acme"},
		{ID: "r2", Ecosystem: ecosystem.NPM, NormalizedPattern: "left-pad"},
	}
	hosted := func(strict *bool) registries.Registry {
		return registries.Registry{Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, StrictMode: strict}
	}
	tests := []struct {
		name        string
		reg         registries.Registry
		reservation []Reservation
		pkg         string
		allowed     bool
		coveredBy   string
	}{
		{"strict, covered by a scope", hosted(boolPtr(true)), rs, "@acme/web", true, "r1"},
		{"strict, covered by an exact name", hosted(boolPtr(true)), rs, "left-pad", true, "r2"},
		{"strict, not covered", hosted(boolPtr(true)), rs, "@other/web", false, ""},
		{"strict, no reservations at all", hosted(boolPtr(true)), nil, "@acme/web", false, ""},
		{"strict is the default when unset", hosted(nil), rs, "@other/web", false, ""},
		{"not strict, not covered", hosted(boolPtr(false)), rs, "@other/web", true, ""},
		{"not strict, covered", hosted(boolPtr(false)), rs, "@acme/web", true, "r1"},
		{"mirror never accepts a publish", registries.Registry{Ecosystem: ecosystem.NPM, Kind: registries.KindMirror}, rs, "@acme/web", false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := Decide(tc.reg, tc.reservation, tc.pkg)
			if d.Allowed != tc.allowed {
				t.Fatalf("Allowed = %v (%q), want %v", d.Allowed, d.Reason, tc.allowed)
			}
			if !d.Allowed && d.Reason == "" {
				t.Fatalf("a refusal needs a reason")
			}
			switch {
			case tc.coveredBy == "" && d.CoveredBy != nil:
				t.Fatalf("CoveredBy = %v, want nil", d.CoveredBy.ID)
			case tc.coveredBy != "" && (d.CoveredBy == nil || d.CoveredBy.ID != tc.coveredBy):
				t.Fatalf("CoveredBy = %v, want %s", d.CoveredBy, tc.coveredBy)
			}
		})
	}
}

type listStore struct {
	Store
	rs  []Reservation
	err error
}

func (l listStore) List(context.Context, string, string) ([]Reservation, error) { return l.rs, l.err }

func TestCheckPublish(t *testing.T) {
	reg := registries.Registry{ID: "g", TenantID: "t", Ecosystem: ecosystem.PyPI, Kind: registries.KindHosted}
	s := listStore{rs: []Reservation{{ID: "r", NormalizedPattern: "acme-*"}}}

	if d, err := CheckPublish(context.Background(), s, reg, "Acme_Tools"); err != nil || !d.Allowed {
		t.Fatalf("covered name: %+v, %v", d, err)
	}
	if d, err := CheckPublish(context.Background(), s, reg, "requests"); err != nil || d.Allowed {
		t.Fatalf("uncovered name under strict mode: %+v, %v", d, err)
	}
	boom := errors.New("boom")
	if _, err := CheckPublish(context.Background(), listStore{err: boom}, reg, "x"); !errors.Is(err, boom) {
		t.Fatalf("store error: got %v", err)
	}
}
