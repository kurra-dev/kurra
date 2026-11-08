package npm

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Masterminds/semver/v3"
)

// MarkPackument marks deprecated, with the message mark returns, every version
// of a packument that a download will be refused, and keeps dist-tags off
// them. The version stays listed: a client that asked for exactly it reaches
// the download and reads the refusal, and npm and pnpm prefer a version that
// is not deprecated when a range allows one. mark is called with the version
// and its release time, the "time" entry (zero when absent or unparseable).
// When some versions have no time, resolve (optional) is called once with them
// and may supply the missing times. prepare (optional) is called once with
// every version before mark is. changed is false, and out is body, when
// nothing was marked.
//
// If "latest" pointed at a marked version it moves to the highest unmarked
// stable version, or is dropped when only prereleases (or nothing) remain.
// Every other field is carried through untouched.
func MarkPackument(body []byte, resolve func(versions []string) map[string]time.Time, prepare func(versions []string), mark func(version string, releasedAt time.Time) string) (out []byte, changed bool, err error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, false, fmt.Errorf("npm: parse packument: %w", err)
	}
	rawVersions, ok := doc["versions"]
	if !ok {
		return body, false, nil
	}
	var versions map[string]json.RawMessage
	if err := json.Unmarshal(rawVersions, &versions); err != nil {
		return nil, false, fmt.Errorf("npm: parse packument versions: %w", err)
	}

	var times map[string]json.RawMessage
	if raw, ok := doc["time"]; ok {
		if err := json.Unmarshal(raw, &times); err != nil {
			return nil, false, fmt.Errorf("npm: parse packument time: %w", err)
		}
	}

	released := make(map[string]time.Time, len(versions))
	var missing []string
	for v := range versions {
		var s string
		if raw, ok := times[v]; ok && json.Unmarshal(raw, &s) == nil {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				released[v] = t
				continue
			}
		}
		missing = append(missing, v)
	}
	if len(missing) > 0 && resolve != nil {
		for v, t := range resolve(missing) {
			released[v] = t
		}
	}

	if prepare != nil {
		all := make([]string, 0, len(versions))
		for v := range versions {
			all = append(all, v)
		}
		prepare(all)
	}
	marks := map[string]string{}
	for v := range versions {
		if msg := mark(v, released[v]); msg != "" {
			marks[v] = msg
		}
	}
	if len(marks) == 0 {
		return body, false, nil
	}
	usable := make(map[string]json.RawMessage, len(versions))
	for v, raw := range versions {
		if marks[v] == "" {
			usable[v] = raw
		}
	}
	for v, msg := range marks {
		marked, err := markDeprecated(versions[v], msg)
		if err != nil {
			return nil, false, err
		}
		versions[v] = marked
	}

	if doc["versions"], err = json.Marshal(versions); err != nil {
		return nil, false, err
	}
	if raw, ok := doc["dist-tags"]; ok {
		tags, err := fixDistTags(raw, marks, usable)
		if err != nil {
			return nil, false, err
		}
		doc["dist-tags"] = tags
	}
	out, err = json.Marshal(doc)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// markDeprecated sets the "deprecated" field of one version's manifest.
func markDeprecated(manifest json.RawMessage, msg string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(manifest, &fields); err != nil {
		return nil, fmt.Errorf("npm: parse packument version: %w", err)
	}
	m, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	fields["deprecated"] = m
	return json.Marshal(fields)
}

// fixDistTags drops every tag that points at a marked version, and moves
// "latest" to the highest of the unmarked versions when it was one of them.
func fixDistTags(raw json.RawMessage, marked map[string]string, remaining map[string]json.RawMessage) (json.RawMessage, error) {
	var tags map[string]string
	if err := json.Unmarshal(raw, &tags); err != nil {
		return nil, fmt.Errorf("npm: parse packument dist-tags: %w", err)
	}
	latestMarked := false
	for tag, v := range tags {
		if _, isMarked := marked[v]; isMarked {
			delete(tags, tag)
			if tag == "latest" {
				latestMarked = true
			}
		}
	}
	if latestMarked {
		if v := highestStable(remaining); v != "" {
			tags["latest"] = v
		}
	}
	return json.Marshal(tags)
}

// highestStable returns the highest non-prerelease semver key, or "".
func highestStable(versions map[string]json.RawMessage) string {
	var best *semver.Version
	bestKey := ""
	for key := range versions {
		v, err := semver.StrictNewVersion(key)
		if err != nil || v.Prerelease() != "" {
			continue
		}
		if best == nil || v.GreaterThan(best) {
			best, bestKey = v, key
		}
	}
	return bestKey
}
