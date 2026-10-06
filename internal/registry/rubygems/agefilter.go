package rubygems

import (
	"bytes"
	"time"
)

// FilterInfo drops the lines of a compact-index info document whose version
// hides reports true for. A line's version is its first field, platform
// suffix included, and its time is the created_at requirement (zero when the
// line has none). The "---" header and every kept line stay byte-identical;
// when nothing is dropped body itself is returned and changed is false.
func FilterInfo(body []byte, hides func(version string, releasedAt time.Time) bool) (out []byte, changed bool) {
	var buf *bytes.Buffer
	for start := 0; start < len(body); {
		next := len(body)
		line := body[start:]
		if end := bytes.IndexByte(line, '\n'); end >= 0 {
			next = start + end + 1
			line = line[:end]
		}
		drop := false
		if version, _, ok := bytes.Cut(bytes.TrimSpace(line), []byte(" ")); ok && len(version) > 0 && string(version) != "---" {
			drop = hides(string(version), parseReleaseTimes(line)[string(version)])
		}
		switch {
		case drop && buf == nil:
			buf = bytes.NewBuffer(make([]byte, 0, len(body)))
			buf.Write(body[:start])
		case !drop && buf != nil:
			buf.Write(body[start:next])
		}
		start = next
	}
	if buf == nil {
		return body, false
	}
	return buf.Bytes(), true
}
