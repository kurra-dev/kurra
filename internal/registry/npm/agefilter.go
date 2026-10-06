package npm

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Masterminds/semver/v3"
)

// FilterPackument removes every version hides reports from a packument and
// repairs dist-tags so none points at a removed version. A version's release
// time is its "time" entry (zero when absent or unparseable). When some
// versions have no time, resolve (optional) is called once with them and may
// supply the missing times. changed is false, and out is body, when nothing
// was hidden.
//
// If "latest" was removed it moves to the highest remaining stable version,
// or is dropped when only prereleases (or nothing) remain. Every other field
// is carried through untouched.
func FilterPackument(body []byte, resolve func(versions []string) map[string]time.Time, hides func(version string, releasedAt time.Time) bool) (out []byte, changed bool, err error) {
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

	removed := map[string]bool{}
	for v := range versions {
		if hides(v, released[v]) {
			removed[v] = true
		}
	}
	if len(removed) == 0 {
		return body, false, nil
	}
	for v := range removed {
		delete(versions, v)
		delete(times, v)
	}

	if doc["versions"], err = json.Marshal(versions); err != nil {
		return nil, false, err
	}
	if times != nil {
		if doc["time"], err = json.Marshal(times); err != nil {
			return nil, false, err
		}
	}
	if raw, ok := doc["dist-tags"]; ok {
		tags, err := fixDistTags(raw, removed, versions)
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

func fixDistTags(raw json.RawMessage, removed map[string]bool, remaining map[string]json.RawMessage) (json.RawMessage, error) {
	var tags map[string]string
	if err := json.Unmarshal(raw, &tags); err != nil {
		return nil, fmt.Errorf("npm: parse packument dist-tags: %w", err)
	}
	latestRemoved := false
	for tag, v := range tags {
		if removed[v] {
			delete(tags, tag)
			if tag == "latest" {
				latestRemoved = true
			}
		}
	}
	if latestRemoved {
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
