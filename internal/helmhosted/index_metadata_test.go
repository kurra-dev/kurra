package helmhosted_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	yamlv3 "gopkg.in/yaml.v3"
)

// One chart's metadata must not make the registry's classic index.yaml
// unparseable for every chart: a push with such metadata is refused, or the
// index it lands in still parses.
func TestClassicIndex_ChartMetadataCannotBreakTheIndex(t *testing.T) {
	cases := map[string]map[string]any{
		"carriage return in a value": {"description": "a\rb"},
		"line separator in a value":  {"description": "a" + string(rune(0x2028)) + "b"},
		"newline in a key":           {"x\ny": "1"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			if rec := s.push(s.regA.Hostname, "member", "good", newChart(t, "good", "1.0.0", "a"), created1); rec.Code != http.StatusCreated {
				t.Fatalf("push good: %d %s", rec.Code, rec.Body)
			}
			c := newChart(t, "evil", "1.0.0", "b")
			meta := map[string]any{"apiVersion": "v2", "name": "evil", "version": "1.0.0"}
			maps.Copy(meta, extra)
			var err error
			if c.config, err = json.Marshal(meta); err != nil {
				t.Fatal(err)
			}
			if rec := s.push(s.regA.Hostname, "member", "evil", c, created1); rec.Code != http.StatusCreated {
				return // refused at push: fine
			}

			rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("index.yaml: %d %s", rec.Code, rec.Body)
			}
			var idx struct {
				Entries map[string][]map[string]any `yaml:"entries"`
			}
			if err := yamlv3.Unmarshal(rec.Body.Bytes(), &idx); err != nil {
				t.Fatalf("one chart's metadata made index.yaml unparseable: %v", err)
			}
			if len(idx.Entries["good"]) != 1 {
				t.Fatalf("index lost the good chart: %v", idx.Entries)
			}
		})
	}
}
