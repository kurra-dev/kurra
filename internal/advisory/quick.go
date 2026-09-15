package advisory

import (
	"encoding/json"
	"fmt"
)

// quickDependencyNode is one entry in audits/quick's nested "dependencies"
// tree — the classic package-lock.json v1 / npm-shrinkwrap resolved-tree
// shape: an exact installed version (npm's own installed-tree shape
// guarantees this is never a range, unlike bulk's client-submitted input
// — see ParseQuickRequest's doc), dev/optional flags, and its own nested
// "dependencies" for transitive deps at any depth.
type quickDependencyNode struct {
	Version      string                         `json:"version"`
	Dev          bool                           `json:"dev,omitempty"`
	Optional     bool                           `json:"optional,omitempty"`
	Dependencies map[string]quickDependencyNode `json:"dependencies,omitempty"`
}

// quickRequest is audits/quick's request body shape — see the real
// verified example in this task's own doc: {"name","version","requires"
// (a flat name→spec map of the project's own declared dependencies, not
// consulted here), "dependencies" (the resolved tree, below)}.
type quickRequest struct {
	Name         string                         `json:"name"`
	Version      string                         `json:"version"`
	Dependencies map[string]quickDependencyNode `json:"dependencies"`
}

// DependencyCounts tallies audits/quick's four dependency-count metadata
// fields — counted from the submitted tree structure itself, not from
// the resolved advisories — see BuildQuickResponse.
type DependencyCounts struct {
	Dependencies         int
	DevDependencies      int
	OptionalDependencies int
	TotalDependencies    int
}

// ParseQuickRequest parses a client's raw audits/quick POST body into a
// flattened, deduplicated set of (name, version) pairs — every node in
// the nested "dependencies" tree, at any depth — plus the dependency-
// count tally BuildQuickResponse's .metadata needs. There's no range/
// passthrough case here, unlike bulk: npm's own installed-tree shape
// only ever carries resolved exact versions, so every pair returned here
// is cache-eligible.
func ParseQuickRequest(body []byte) (pairs []NameVersion, counts DependencyCounts, err error) {
	var req quickRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, DependencyCounts{}, fmt.Errorf("advisory: parse quick request: %w", err)
	}

	seen := make(map[NameVersion]bool)
	var walk func(nodes map[string]quickDependencyNode)
	walk = func(nodes map[string]quickDependencyNode) {
		for name, node := range nodes {
			counts.TotalDependencies++
			switch {
			case node.Dev:
				counts.DevDependencies++
			case node.Optional:
				counts.OptionalDependencies++
			default:
				counts.Dependencies++
			}

			if node.Version != "" {
				nv := NameVersion{Name: name, Version: node.Version}
				if !seen[nv] {
					seen[nv] = true
					pairs = append(pairs, nv)
				}
			}
			if len(node.Dependencies) > 0 {
				walk(node.Dependencies)
			}
		}
	}
	walk(req.Dependencies)

	return pairs, counts, nil
}

// quickResponse is audits/quick's response shape, matching the real
// verified example: .actions/.muted are always empty arrays — real
// upstream returns [] in every case observed so far, so this cache
// reports the same rather than attempting to compute npm's own
// fix-availability logic (a client-side arborist concern this proxy
// has no tree to run it against anyway).
type quickResponse struct {
	Actions    []json.RawMessage          `json:"actions"`
	Advisories map[string]json.RawMessage `json:"advisories"`
	Muted      []json.RawMessage          `json:"muted"`
	Metadata   quickMetadata              `json:"metadata"`
}

type quickMetadata struct {
	Vulnerabilities      map[string]int `json:"vulnerabilities"`
	Dependencies         int            `json:"dependencies"`
	DevDependencies      int            `json:"devDependencies"`
	OptionalDependencies int            `json:"optionalDependencies"`
	TotalDependencies    int            `json:"totalDependencies"`
}

// BuildQuickResponse reassembles an audits/quick response from pairs'
// resolved advisories (Resolver.Resolve's result — pairs here is always
// ParseQuickRequest's full pair list, since audits/quick has no
// passthrough case) and counts (also from ParseQuickRequest).
// .advisories is id-keyed, deduplicated across every dependency version
// in the tree (the same advisory can legitimately apply to two different
// installed versions of the same transitive dependency).
// .metadata.vulnerabilities is summed once per distinct advisory (not
// once per affected package/version) from each advisory's own severity
// field.
func BuildQuickResponse(pairs []NameVersion, resolved map[NameVersion]json.RawMessage, counts DependencyCounts) ([]byte, error) {
	var all []json.RawMessage
	for _, nv := range pairs {
		data, ok := resolved[nv]
		if !ok || len(data) == 0 {
			continue
		}
		var advisories []json.RawMessage
		if err := json.Unmarshal(data, &advisories); err != nil {
			return nil, fmt.Errorf("advisory: decode cached advisories for %s@%s: %w", nv.Name, nv.Version, err)
		}
		all = append(all, advisories...)
	}
	deduped := dedupAdvisoriesByID(all)

	advisoriesOut := make(map[string]json.RawMessage, len(deduped))
	vulnCounts := map[string]int{"info": 0, "low": 0, "moderate": 0, "high": 0, "critical": 0}
	for _, a := range deduped {
		var meta struct {
			ID       json.Number `json:"id"`
			Severity string      `json:"severity"`
		}
		if err := json.Unmarshal(a, &meta); err != nil {
			return nil, fmt.Errorf("advisory: decode cached advisory id/severity: %w", err)
		}
		if meta.ID != "" {
			advisoriesOut[meta.ID.String()] = a
		}
		if meta.Severity != "" {
			vulnCounts[meta.Severity]++
		}
	}

	resp := quickResponse{
		Actions:    []json.RawMessage{},
		Advisories: advisoriesOut,
		Muted:      []json.RawMessage{},
		Metadata: quickMetadata{
			Vulnerabilities:      vulnCounts,
			Dependencies:         counts.Dependencies,
			DevDependencies:      counts.DevDependencies,
			OptionalDependencies: counts.OptionalDependencies,
			TotalDependencies:    counts.TotalDependencies,
		},
	}
	return json.Marshal(resp)
}
