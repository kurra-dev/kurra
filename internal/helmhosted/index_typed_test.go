package helmhosted_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	yamlv3 "gopkg.in/yaml.v3"
)

// helmIndex mirrors the typed shape Helm decodes index.yaml into
// (repo.IndexFile → repo.ChartVersion → chart.Metadata): a field of the wrong
// type fails the whole document for every chart.
type helmIndex struct {
	APIVersion string                        `yaml:"apiVersion"`
	Generated  string                        `yaml:"generated"`
	Entries    map[string][]helmChartVersion `yaml:"entries"`
}

type helmChartVersion struct {
	Name         string            `yaml:"name"`
	Version      string            `yaml:"version"`
	APIVersion   string            `yaml:"apiVersion"`
	AppVersion   string            `yaml:"appVersion"`
	Description  string            `yaml:"description"`
	Keywords     []string          `yaml:"keywords"`
	Maintainers  []map[string]any  `yaml:"maintainers"`
	Deprecated   bool              `yaml:"deprecated"`
	Annotations  map[string]string `yaml:"annotations"`
	Digest       string            `yaml:"digest"`
	Created      string            `yaml:"created"`
	URLs         []string          `yaml:"urls"`
	Home         string            `yaml:"home"`
	Icon         string            `yaml:"icon"`
	Sources      []string          `yaml:"sources"`
	KubeVersion  string            `yaml:"kubeVersion"`
	Type         string            `yaml:"type"`
	Dependencies []map[string]any  `yaml:"dependencies"`
}

// A chart whose metadata has a field of the wrong type is refused at push, or
// left out of the index, so the index still decodes as Helm decodes it.
func TestClassicIndex_WrongTypedMetadataCannotBreakTheIndex(t *testing.T) {
	for name, extra := range map[string]map[string]any{
		"keywords as a string":          {"keywords": "x"},
		"deprecated as a string":        {"deprecated": "yes"},
		"description as a number":       {"description": 123},
		"annotation value as an object": {"annotations": map[string]any{"a": map[string]any{"b": 1}}},
	} {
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
			var idx helmIndex
			if err := yamlv3.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&idx); err != nil {
				t.Fatalf("one chart's metadata made index.yaml undecodable as Helm decodes it: %v", err)
			}
		})
	}
}
