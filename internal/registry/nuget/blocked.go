package nuget

import (
	"errors"
	"fmt"
	"strings"
)

// unlistedPublished is the published time nuget.org reports for an unlisted
// version.
const unlistedPublished = "1900-01-01T00:00:00+00:00"

// NormalizeVersion spells a version as the flat container lists it, which is
// how a client names it when it downloads.
func NormalizeVersion(v string) string { return normalizeVersion(v) }

// leafVersion is the version a registration leaf describes: its catalog
// entry's, or for a leaf whose entry is a URL, the one its own URL names.
func leafVersion(leaf map[string]any) (entry map[string]any, version string, ok bool) {
	switch e := leaf["catalogEntry"].(type) {
	case map[string]any:
		v, _ := e["version"].(string)
		return e, normalizeVersion(v), v != ""
	case string:
		id, _ := leaf["@id"].(string)
		id = strings.TrimSuffix(id, ".json")
		v := id[strings.LastIndexByte(id, '/')+1:]
		return nil, normalizeVersion(v), v != ""
	}
	return nil, "", false
}

// walkLeaves calls fn for every registration leaf of doc: an object with a
// catalogEntry.
func walkLeaves(v any, fn func(leaf map[string]any)) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			walkLeaves(e, fn)
		}
	case map[string]any:
		if _, ok := x["catalogEntry"]; ok {
			fn(x)
			return
		}
		for _, child := range x {
			walkLeaves(child, fn)
		}
	}
}

// RegistrationVersions lists the versions, normalised, that a registration
// index, page or leaf describes inline.
func RegistrationVersions(body []byte) ([]string, error) {
	var doc any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid registration document: %w", err)
	}
	var out []string
	seen := map[string]bool{}
	walkLeaves(doc, func(leaf map[string]any) {
		if _, v, ok := leafVersion(leaf); ok && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	})
	return out, nil
}

// MarkRegistration shows each version of a registration document for which
// message returns a reason as unlisted and, unless it already is, deprecated
// with that reason, so a client does not pick it as the newest. A leaf whose
// catalog entry is a URL can only be marked unlisted.
func MarkRegistration(body []byte, message func(version string) string) ([]byte, error) {
	var doc any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid registration document: %w", err)
	}
	walkLeaves(doc, func(leaf map[string]any) {
		entry, version, ok := leafVersion(leaf)
		if !ok {
			return
		}
		msg := message(version)
		if msg == "" {
			return
		}
		if entry == nil {
			leaf["listed"] = false
			return
		}
		entry["listed"] = false
		entry["published"] = unlistedPublished
		if _, deprecated := entry["deprecation"]; !deprecated {
			entry["deprecation"] = map[string]any{"@type": "deprecation", "reasons": []any{"Other"}, "message": msg}
		}
		if _, has := leaf["listed"]; has {
			leaf["listed"] = false
		}
	})
	return encodeJSON(doc)
}

// SearchVersions lists, by lower-case id, the versions, normalised, that the
// rows of a search result name.
func SearchVersions(body []byte) (map[string][]string, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid search result: %w", err)
	}
	rows, _ := doc["data"].([]any)
	out := map[string][]string{}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		id = strings.ToLower(id)
		out[id] = append(out[id], rowVersions(m)...)
	}
	return out, nil
}

// rowVersions are the normalised versions a search row names: its own and
// those of its versions list.
func rowVersions(row map[string]any) []string {
	var out []string
	if v, _ := row["version"].(string); v != "" {
		out = append(out, normalizeVersion(v))
	}
	list, _ := row["versions"].([]any)
	for _, e := range list {
		em, _ := e.(map[string]any)
		if v, _ := em["version"].(string); v != "" {
			out = append(out, normalizeVersion(v))
		}
	}
	return out
}

// DropBlockedFromSearch leaves the versions blocked reports out of a search
// result. A row whose own version is blocked shows the newest version left
// (the versions list is oldest first), and is dropped when none is; totalHits
// is reduced by the rows dropped.
func DropBlockedFromSearch(body []byte, blocked func(id, version string) bool) ([]byte, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid search result: %w", err)
	}
	rows, ok := doc["data"].([]any)
	if !ok {
		return nil, errors.New("nuget: search result has no data array")
	}
	kept := make([]any, 0, len(rows))
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			kept = append(kept, row)
			continue
		}
		id, _ := m["id"].(string)
		id = strings.ToLower(id)
		var left []any
		var newest string
		list, hasList := m["versions"].([]any)
		for _, e := range list {
			em, _ := e.(map[string]any)
			v, _ := em["version"].(string)
			if v != "" && blocked(id, normalizeVersion(v)) {
				continue
			}
			left = append(left, e)
			if v != "" {
				newest = v
			}
		}
		if hasList {
			m["versions"] = left
			if left == nil {
				m["versions"] = []any{}
			}
		}
		if own, _ := m["version"].(string); own != "" && blocked(id, normalizeVersion(own)) {
			if newest == "" {
				continue
			}
			m["version"] = newest
		}
		kept = append(kept, m)
	}
	adjustTotalHits(doc, len(rows)-len(kept))
	doc["data"] = kept
	return encodeJSON(doc)
}

// AutocompleteValues lists the strings of an autocomplete result's data.
func AutocompleteValues(body []byte) ([]string, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid autocomplete result: %w", err)
	}
	rows, _ := doc["data"].([]any)
	var out []string
	for _, row := range rows {
		if s, ok := row.(string); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// DropBlockedFromAutocomplete leaves the versions of an autocomplete by id
// that blocked reports out of the result, reducing totalHits by as many.
func DropBlockedFromAutocomplete(body []byte, blocked func(version string) bool) ([]byte, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid autocomplete result: %w", err)
	}
	rows, ok := doc["data"].([]any)
	if !ok {
		return nil, errors.New("nuget: autocomplete result has no data array")
	}
	kept := make([]any, 0, len(rows))
	for _, row := range rows {
		if s, ok := row.(string); ok && blocked(normalizeVersion(s)) {
			continue
		}
		kept = append(kept, row)
	}
	adjustTotalHits(doc, len(rows)-len(kept))
	doc["data"] = kept
	return encodeJSON(doc)
}
