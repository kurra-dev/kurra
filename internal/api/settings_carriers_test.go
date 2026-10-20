package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// settingsCarriers are the operations whose success response reaches a schema
// with a "settings" property. The tenant and organization records among them
// are redacted by caller (settings_redaction.go); the registry ones are gated
// by registries:read and carry the registry's own settings. A new operation
// that returns such a schema must be added here deliberately, after deciding
// who may see the settings it carries.
var settingsCarriers = map[string]string{
	"GET /api/v1/organizations":                                       "never carries settings",
	"GET /api/v1/organizations/{org_id}":                              "organization settings read key",
	"PUT /api/v1/organizations/{org_id}":                              "organization settings read key",
	"GET /api/v1/organizations/{org_id}/tenants":                      "organization settings read key",
	"POST /api/v1/organizations/{org_id}/tenants":                     "organization settings read key",
	"GET /api/v1/organizations/{org_id}/tenants/mine":                 "never carries settings",
	"PUT /api/v1/organizations/{org_id}/tenants/{tenant_id}":          "organization settings read key",
	"POST /api/v1/organizations/{org_id}/tenants/{tenant_id}/restore": "organization settings read key",
	"GET /api/v1/tenants/{tenant_id}":                                 "tenant settings read key",
	"PUT /api/v1/tenants/{tenant_id}":                                 "tenant settings read key",
}

// refsIn collects the definition names referenced anywhere under v.
func refsIn(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && k == "$ref" {
				out[strings.TrimPrefix(s, "#/definitions/")] = true
				continue
			}
			refsIn(val, out)
		}
	case []any:
		for _, val := range x {
			refsIn(val, out)
		}
	}
}

// TestOpenAPI_SettingsCarriers fails when an operation starts returning a
// schema with a settings property that is not accounted for above. It reads
// the checked-in OpenAPI document, so it follows the swag annotations.
func TestOpenAPI_SettingsCarriers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "openapi", "swagger.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
		Definitions map[string]map[string]any `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	// reaches reports whether def, or any definition it references, has a
	// settings property.
	memo := map[string]bool{}
	var reaches func(name string, seen map[string]bool) bool
	reaches = func(name string, seen map[string]bool) bool {
		if seen[name] {
			return false
		}
		seen[name] = true
		def, ok := doc.Definitions[name]
		if !ok {
			return false
		}
		if props, ok := def["properties"].(map[string]any); ok {
			if _, has := props["settings"]; has {
				return true
			}
		}
		refs := map[string]bool{}
		refsIn(def, refs)
		for ref := range refs {
			if reaches(ref, seen) {
				return true
			}
		}
		return false
	}
	reachesSettings := func(name string) bool {
		if v, ok := memo[name]; ok {
			return v
		}
		v := reaches(name, map[string]bool{})
		memo[name] = v
		return v
	}

	found := map[string]bool{}
	for path, ops := range doc.Paths {
		for method, op := range ops {
			for status, resp := range op.Responses {
				if !strings.HasPrefix(status, "2") {
					continue
				}
				refs := map[string]bool{}
				refsIn(resp, refs)
				for ref := range refs {
					if reachesSettings(ref) {
						found[strings.ToUpper(method)+" "+path] = true
					}
				}
			}
		}
	}

	var unexpected []string
	for key := range found {
		if _, ok := settingsCarriers[key]; !ok && !registrySettingsOperation(key) {
			unexpected = append(unexpected, key)
		}
	}
	sort.Strings(unexpected)
	for _, key := range unexpected {
		t.Errorf("%s returns a schema carrying settings and is not in settingsCarriers: decide who may read them", key)
	}
	for key := range settingsCarriers {
		if !found[key] {
			t.Errorf("settingsCarriers lists %s, which no longer returns settings; drop it", key)
		}
	}
}

// registrySettingsOperation reports whether key is a registry operation,
// whose settings belong to the registry and are gated by registries:read.
func registrySettingsOperation(key string) bool {
	_, path, _ := strings.Cut(key, " ")
	return strings.Contains(path, "/registries")
}
