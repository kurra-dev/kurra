package gomod

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// ListVersions returns the versions of an @v/list body, in order, skipping
// blank lines.
func ListVersions(body []byte) []string {
	var out []string
	for _, line := range strings.Split(string(body), "\n") {
		if v := strings.TrimSpace(line); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// FilterList drops the versions of an @v/list body that hides reports true
// for, given each version's time in times (zero when absent). Order is kept
// and so is a trailing newline; blank lines are dropped. changed is false
// when nothing was removed, and out is then body itself.
func FilterList(body []byte, hides func(version string, releasedAt time.Time) bool, times map[string]time.Time) (out []byte, changed bool) {
	versions := ListVersions(body)
	kept := make([]string, 0, len(versions))
	for _, v := range versions {
		if hides(v, times[v]) {
			changed = true
			continue
		}
		kept = append(kept, v)
	}
	if !changed {
		return body, false
	}
	if len(kept) == 0 {
		return []byte{}, true
	}
	res := strings.Join(kept, "\n")
	if bytes.HasSuffix(body, []byte("\n")) {
		res += "\n"
	}
	return []byte(res), true
}

// LatestInfo parses an @latest body, returning the version it names and its
// time (zero when absent). ok is false when the body is not an info document
// naming a version.
func LatestInfo(body []byte) (version string, releasedAt time.Time, ok bool) {
	var doc struct {
		Version string
		Time    time.Time
	}
	if err := json.Unmarshal(body, &doc); err != nil || doc.Version == "" {
		return "", time.Time{}, false
	}
	return doc.Version, doc.Time, true
}
