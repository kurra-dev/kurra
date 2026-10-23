package api

import (
	"reflect"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/wirecheck"
)

// Every field says whether Run must set it, so a new field cannot be added
// without deciding, and a mistyped tag is caught.
func TestDepsEveryFieldIsClassified(t *testing.T) {
	if got := wirecheck.Unclassified(Deps{}); len(got) > 0 {
		t.Errorf("Deps fields without a wire:\"required\" or wire:\"optional\" tag: %v", got)
	}
}

// A required field must be of a kind whose absence can be seen, and the zero
// Deps must report each of them: a tag the check cannot act on would pass
// silently.
func TestDepsRequiredFieldsAreNilable(t *testing.T) {
	if got := wirecheck.Misplaced(Deps{}); len(got) > 0 {
		t.Errorf("Deps fields tagged required whose type cannot be nil-checked: %v", got)
	}
	missing := wirecheck.Missing(Deps{})
	if len(missing) == 0 {
		t.Fatal("the zero Deps has no required field missing: no field is tagged required")
	}
	typ := reflect.TypeFor[Deps]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		if f.Tag.Get(wirecheck.Tag) == wirecheck.Required && !slices.Contains(missing, f.Name) {
			t.Errorf("required field %s is not reported missing on the zero Deps", f.Name)
		}
	}
}
