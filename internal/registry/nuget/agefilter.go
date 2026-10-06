package nuget

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// AgeHides reports whether version, published at publishedAt (zero when the
// document gives no usable time), is kept out of a listing.
type AgeHides func(version string, publishedAt time.Time) bool

// FilterRegistrationByAge removes the leaves hides refuses from a
// registration index (with inline pages) or a registration page, and keeps
// the structure coherent: a page left empty is dropped from an index, and the
// remaining pages' count, lower and upper, and the index count, are fixed. An
// index whose pages are only named by @id is left as it is; the page document
// is filtered when it is fetched. Every other field is kept as it came. It
// reports whether anything was removed; when not, body is returned unchanged.
func FilterRegistrationByAge(body []byte, hides AgeHides) ([]byte, bool, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, false, fmt.Errorf("nuget: invalid registration document: %w", err)
	}
	rawItems, ok := doc["items"]
	if !ok {
		return body, false, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(rawItems, &items); err != nil {
		return nil, false, fmt.Errorf("nuget: invalid registration items: %w", err)
	}

	changed := false
	if isLeafList(items) {
		kept, err := keepLeaves(items, hides)
		if err != nil {
			return nil, false, err
		}
		if len(kept) == len(items) {
			return body, false, nil
		}
		changed = true
		if err := setPageFields(doc, kept); err != nil {
			return nil, false, err
		}
	} else {
		pages := make([]json.RawMessage, 0, len(items))
		for _, raw := range items {
			page, drop, pageChanged, err := filterPage(raw, hides)
			if err != nil {
				return nil, false, err
			}
			if drop {
				changed = true
				continue
			}
			changed = changed || pageChanged
			pages = append(pages, page)
		}
		if !changed {
			return body, false, nil
		}
		if err := setItems(doc, pages); err != nil {
			return nil, false, err
		}
	}
	if !changed {
		return body, false, nil
	}
	out, err := encodeJSON(doc)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// FilterVersionsByAge removes the versions hides refuses from a flat container
// version list. The list carries no times, so times resolves them (keyed by
// the version as listed); a version it does not know has the zero time.
func FilterVersionsByAge(body []byte, times func([]string) map[string]time.Time, hides AgeHides) ([]byte, bool, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, false, fmt.Errorf("nuget: invalid version list: %w", err)
	}
	raw, ok := doc["versions"]
	if !ok {
		return body, false, nil
	}
	var versions []string
	if err := json.Unmarshal(raw, &versions); err != nil {
		return nil, false, fmt.Errorf("nuget: invalid version list: %w", err)
	}
	var known map[string]time.Time
	if times != nil {
		known = times(versions)
	}
	kept := make([]string, 0, len(versions))
	for _, v := range versions {
		if !hides(normalizeVersion(v), known[v]) {
			kept = append(kept, v)
		}
	}
	if len(kept) == len(versions) {
		return body, false, nil
	}
	if doc["versions"], ok = marshalRaw(kept); !ok {
		return nil, false, errors.New("nuget: cannot encode version list")
	}
	out, err := encodeJSON(doc)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// isLeafList reports whether items are leaves (a page document) rather than
// pages (an index). An empty list is taken as leaves: there is nothing to
// filter.
func isLeafList(items []json.RawMessage) bool {
	for _, raw := range items {
		var probe map[string]json.RawMessage
		if json.Unmarshal(raw, &probe) != nil {
			continue
		}
		_, leaf := probe["catalogEntry"]
		return leaf
	}
	return true
}

// filterPage filters one page of an index. A page without inline leaves is
// returned as it is; a page left with none is dropped.
func filterPage(raw json.RawMessage, hides AgeHides) (page json.RawMessage, drop, changed bool, err error) {
	var p map[string]json.RawMessage
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, false, false, fmt.Errorf("nuget: invalid registration page: %w", err)
	}
	rawLeaves, ok := p["items"]
	if !ok {
		return raw, false, false, nil
	}
	var leaves []json.RawMessage
	if err := json.Unmarshal(rawLeaves, &leaves); err != nil {
		return nil, false, false, fmt.Errorf("nuget: invalid registration page items: %w", err)
	}
	kept, err := keepLeaves(leaves, hides)
	if err != nil {
		return nil, false, false, err
	}
	if len(kept) == len(leaves) {
		return raw, false, false, nil
	}
	if len(kept) == 0 {
		return nil, true, true, nil
	}
	if err := setPageFields(p, kept); err != nil {
		return nil, false, false, err
	}
	out, err := encodeJSON(p)
	if err != nil {
		return nil, false, false, err
	}
	return out, false, true, nil
}

// keepLeaves returns the leaves hides does not refuse. A leaf without a
// version is kept: there is nothing to decide on.
func keepLeaves(leaves []json.RawMessage, hides AgeHides) ([]json.RawMessage, error) {
	kept := make([]json.RawMessage, 0, len(leaves))
	for _, raw := range leaves {
		var leaf registrationLeaf
		if err := json.Unmarshal(raw, &leaf); err != nil {
			return nil, fmt.Errorf("nuget: invalid registration leaf: %w", err)
		}
		v := normalizeVersion(leaf.CatalogEntry.Version)
		if v == "" || !hides(v, leafPublished(leaf.CatalogEntry.Published)) {
			kept = append(kept, raw)
		}
	}
	return kept, nil
}

// leafPublished parses a catalog entry's publish time; an unlisted version
// (published 1900), an empty or an unparsable time is the zero time.
func leafPublished(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1900 {
		return time.Time{}
	}
	return t
}

// setPageFields stores kept as the page's items and fixes its count, lower and
// upper. A lower or upper that still names the first or last leaf is kept as
// spelled.
func setPageFields(page map[string]json.RawMessage, kept []json.RawMessage) error {
	if err := setItems(page, kept); err != nil {
		return err
	}
	if len(kept) == 0 {
		return nil
	}
	for _, f := range []struct {
		key  string
		leaf json.RawMessage
	}{{"lower", kept[0]}, {"upper", kept[len(kept)-1]}} {
		var leaf registrationLeaf
		if err := json.Unmarshal(f.leaf, &leaf); err != nil {
			return fmt.Errorf("nuget: invalid registration leaf: %w", err)
		}
		want := normalizeVersion(leaf.CatalogEntry.Version)
		if want == "" {
			continue
		}
		var have string
		if raw, ok := page[f.key]; ok {
			_ = json.Unmarshal(raw, &have)
		}
		if normalizeVersion(have) == want {
			continue
		}
		raw, ok := marshalRaw(want)
		if !ok {
			return errors.New("nuget: cannot encode page bound")
		}
		page[f.key] = raw
	}
	return nil
}

func setItems(doc map[string]json.RawMessage, items []json.RawMessage) error {
	if items == nil {
		items = []json.RawMessage{}
	}
	raw, ok := marshalRaw(items)
	if !ok {
		return errors.New("nuget: cannot encode registration items")
	}
	doc["items"] = raw
	doc["count"] = json.RawMessage(strconv.Itoa(len(items)))
	return nil
}

func marshalRaw(v any) (json.RawMessage, bool) {
	b, err := encodeJSON(v)
	return b, err == nil
}
