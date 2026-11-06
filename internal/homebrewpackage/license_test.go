package homebrewpackage

import (
	"context"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// licenseLookup is a Lookup of bottles by digest and licenses by formula
// version.
type licenseLookup struct {
	Lookup
	bottles    map[string]BottleRow
	conflicted map[string]bool
	byVersion  map[string]string
	err        error
}

func (l licenseLookup) Bottle(_ context.Context, digest string) (BottleRow, bool, error) {
	if l.err != nil {
		return BottleRow{}, false, l.err
	}
	if l.conflicted[digest] {
		return BottleRow{}, false, ErrConflicted
	}
	row, ok := l.bottles[digest]
	return row, ok, nil
}

func (l licenseLookup) License(_ context.Context, formula, version string) (string, bool, error) {
	s, ok := l.byVersion[formula+"@"+version]
	return s, ok, nil
}

func TestLicenses(t *testing.T) {
	const a, b, c = "sha256:aa", "sha256:bb", "sha256:cc"
	lookup := licenseLookup{
		bottles: map[string]BottleRow{
			a: {Digest: a, Formula: "jq", Version: "1.8.2", License: "MIT"},
			b: {Digest: b, Formula: "jq", Version: "1.8.1"},
		},
		conflicted: map[string]bool{c: true},
		byVersion:  map[string]string{"jq@1.8.1": "MIT", "jq@1.8.0": "BSD-3-Clause"},
	}
	for _, tc := range []struct {
		name string
		art  registry.Artifact
		want string
		ok   bool
	}{
		{"the bottle's own", registry.Artifact{Name: "jq", Version: "1.8.2", Path: "blobs/" + a}, "MIT", true},
		{"a bottle naming none takes its version's", registry.Artifact{Name: "jq", Version: "1.8.1", Path: "blobs/" + b}, "MIT", true},
		{"a conflicted digest has none", registry.Artifact{Name: "jq", Version: "1.8.0", Path: "blobs/" + c}, "", false},
		{"no path: the version's", registry.Artifact{Name: "jq", Version: "1.8.0"}, "BSD-3-Clause", true},
		{"no version: none", registry.Artifact{Name: "jq"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := Licenses{Lookup: lookup}.License(context.Background(), tc.art)
			if err != nil || got != tc.want || ok != tc.ok {
				t.Fatalf("= %q, %v, %v; want %q, %v", got, ok, err, tc.want, tc.ok)
			}
		})
	}
	lookup.err = errors.New("down")
	if _, _, err := (Licenses{Lookup: lookup}).License(context.Background(), registry.Artifact{Name: "jq", Version: "1.8.2", Path: "blobs/" + a}); err == nil {
		t.Error("a failed lookup was not an error")
	}
}
