package registries

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// slugRules is the table the console's slug validator is held to as well, so
// the two cannot drift apart.
const slugRules = "../../web/src/app/screens/registry-common/slug-rules.json"

type slugRulesFile struct {
	Reserved []string `json:"reserved"`
	Cases    []struct {
		Slug     string `json:"slug"`
		Repeat   int    `json:"repeat"`
		Path     bool   `json:"path"`
		Hostname bool   `json:"hostname"`
	} `json:"cases"`
}

func loadSlugRules(t *testing.T) slugRulesFile {
	t.Helper()
	raw, err := os.ReadFile(slugRules)
	if err != nil {
		t.Fatal(err)
	}
	var f slugRulesFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", slugRules, err)
	}
	return f
}

func TestSlugRulesTable(t *testing.T) {
	f := loadSlugRules(t)
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		slug := c.Slug
		if c.Repeat > 0 {
			slug = strings.Repeat(slug, c.Repeat)
		}
		if got := ValidateSlugFor(AddressingPath, slug) == nil; got != c.Path {
			t.Errorf("path slug %q: valid = %v, table says %v", slug, got, c.Path)
		}
		if got := ValidateSlugFor(AddressingHostname, slug) == nil; got != c.Hostname {
			t.Errorf("hostname slug %q: valid = %v, table says %v", slug, got, c.Hostname)
		}
	}
}

func TestSlugRulesTableReservedLabels(t *testing.T) {
	want := slices.Sorted(maps.Keys(reservedLabels))
	got := slices.Sorted(slices.Values(loadSlugRules(t).Reserved))
	if !slices.Equal(got, want) {
		t.Fatalf("%s reserved = %v, want registries.reservedLabels = %v", slugRules, got, want)
	}
}
