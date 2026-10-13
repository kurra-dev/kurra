package composer

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Licenses returns the licenses a package document (the body of
// p2/<vendor>/<package>.json) states for one version of name. A Composer
// "license" field is a list of SPDX identifiers (or "proprietary") of which
// the package may be used under any one, so a caller joins them with OR. found
// is false when the document lists no such version, or states no license for
// it.
//
// The version is matched as the document spells it, or without a leading "v"
// ("v1.2.3" and "1.2.3" are one release), or by its normalized form
// ("1.2.3.0"). A document that is minified (as Packagist's are) is expanded
// first, so a version whose license was not repeated inherits the one before it.
func Licenses(body []byte, name, version string) (licenses []string, found bool, err error) {
	var doc struct {
		Minified string                      `json:"minified"`
		Packages map[string][]map[string]any `json:"packages"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, false, fmt.Errorf("composer: decode provider document: %w", err)
	}
	want := strings.TrimPrefix(version, "v")
	for key, versions := range doc.Packages {
		if !strings.EqualFold(key, name) {
			continue
		}
		if doc.Minified != "" {
			versions = expandVersions(versions)
		}
		for _, v := range versions {
			if !sameVersion(v, version, want) {
				continue
			}
			return licenseList(v["license"]), len(licenseList(v["license"])) > 0, nil
		}
	}
	return nil, false, nil
}

func sameVersion(v map[string]any, version, trimmed string) bool {
	for _, field := range []string{"version", "version_normalized"} {
		if s, _ := v[field].(string); s != "" && (s == version || strings.TrimPrefix(s, "v") == trimmed) {
			return true
		}
	}
	return false
}

// licenseList reads a "license" value: a list of strings, or one string.
func licenseList(v any) []string {
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, e := range x {
			if s, _ := e.(string); strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}
