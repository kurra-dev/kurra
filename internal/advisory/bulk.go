package advisory

import (
	"encoding/json"
	"fmt"
)

// ParseBulkRequest parses a client's raw advisories/bulk POST body —
// `{"pkgname": ["version-or-range", ...], ...}` — into exact-version
// pairs (cache-eligible) and passthrough pairs (a real range/specifier —
// see IsExactVersion) that must always go straight to upstream, uncached.
// Duplicate (name, version) entries, cacheable or passthrough, are
// deduplicated — repeating one costs nothing on the wire, but there's no
// reason to look it up or send it upstream twice within one request.
func ParseBulkRequest(body []byte) (pairs, passthrough []NameVersion, err error) {
	var req map[string][]string
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, nil, fmt.Errorf("advisory: parse bulk request: %w", err)
	}

	seen := make(map[NameVersion]bool)
	for name, versions := range req {
		for _, v := range versions {
			nv := NameVersion{Name: name, Version: v}
			if seen[nv] {
				continue
			}
			seen[nv] = true
			if IsExactVersion(v) {
				pairs = append(pairs, nv)
			} else {
				passthrough = append(passthrough, nv)
			}
		}
	}
	return pairs, passthrough, nil
}

// BuildBulkResponse reassembles an advisories/bulk response —
// `{"pkgname": [advisory, ...], ...}` — from pairs' and passthrough's
// resolved advisories (Resolver.Resolve's result). A package appears in
// the response only if at least one of its requested versions resolved
// to a non-empty advisory list — matching real registry.npmjs.org's own
// behavior (verified live: a clean package's key is entirely absent, not
// present with an empty array). A package requested at more than one
// version has its versions' advisories unioned and deduplicated by
// advisory id.
func BuildBulkResponse(pairs, passthrough []NameVersion, resolved map[NameVersion]json.RawMessage) ([]byte, error) {
	byPackage := make(map[string][]json.RawMessage)

	collect := func(nv NameVersion) error {
		data, ok := resolved[nv]
		if !ok || len(data) == 0 {
			return nil
		}
		var advisories []json.RawMessage
		if err := json.Unmarshal(data, &advisories); err != nil {
			return fmt.Errorf("advisory: decode cached advisories for %s@%s: %w", nv.Name, nv.Version, err)
		}
		byPackage[nv.Name] = append(byPackage[nv.Name], advisories...)
		return nil
	}

	for _, nv := range pairs {
		if err := collect(nv); err != nil {
			return nil, err
		}
	}
	for _, nv := range passthrough {
		if err := collect(nv); err != nil {
			return nil, err
		}
	}

	resp := make(map[string][]json.RawMessage, len(byPackage))
	for name, advisories := range byPackage {
		if deduped := dedupAdvisoriesByID(advisories); len(deduped) > 0 {
			resp[name] = deduped
		}
	}
	return json.Marshal(resp)
}

// SplitForUpstream splits pairs into groups safe to send as one
// advisories/bulk upstream request body each — at most one version per
// package name per group.
//
// This exists because real upstream's response is keyed by package name
// only, not name+version: verified live that requesting two different
// versions of the same package in one call (`{"lodash":["4.17.4",
// "4.17.20"]}`) returns the union of every advisory matching *either*
// version under one flat "lodash" array, with no per-version attribution
// beyond each advisory's own vulnerable_versions range string. Safely
// splitting that union back out per requested version would mean
// reimplementing semver range intersection against vulnerable_versions
// — exactly the burden this cache already avoids for passthrough ranges
// (see Resolver.Resolve's doc). Grouping this way sidesteps it entirely:
// each group has at most one version per name, so its response maps
// unambiguously back to the exact pair that produced it.
//
// Pairs are placed greedily — the first pair for a given name lands in
// group 0, a second pair for that same name lands in group 1, and so on
// — so this only produces more than one group when the input actually
// contains more than one version of the same package, which is the
// uncommon case (a project auditing two different installed versions of
// one dependency at once).
func SplitForUpstream(pairs []NameVersion) [][]NameVersion {
	var groups [][]NameVersion
	var seenPerGroup []map[string]bool

	for _, p := range pairs {
		placed := false
		for i, seen := range seenPerGroup {
			if !seen[p.Name] {
				groups[i] = append(groups[i], p)
				seen[p.Name] = true
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []NameVersion{p})
			seenPerGroup = append(seenPerGroup, map[string]bool{p.Name: true})
		}
	}
	return groups
}

// advisoryID is enough of an advisory object's own shape to dedup by id
// — every field upstream's advisories/bulk (and this cache's stored
// entries, which are just upstream's own objects) carries one of.
type advisoryID struct {
	ID json.Number `json:"id"`
}

// dedupAdvisoriesByID drops later duplicates (by "id"; falling back to
// an exact byte-for-byte match if an entry has no parseable id) from
// advisories, preserving first-seen order.
func dedupAdvisoriesByID(advisories []json.RawMessage) []json.RawMessage {
	seen := make(map[string]bool, len(advisories))
	out := make([]json.RawMessage, 0, len(advisories))
	for _, a := range advisories {
		key := string(a)
		var idv advisoryID
		if err := json.Unmarshal(a, &idv); err == nil && idv.ID != "" {
			key = "id:" + idv.ID.String()
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
	}
	return out
}
