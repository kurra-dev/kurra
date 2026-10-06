package cargo

import (
	"bytes"
	"encoding/json"
	"time"
)

// FilterIndex drops the lines of a sparse-index file whose version hides
// reports as hidden. releasedAt is the line's pubtime, zero when the line has
// none or it does not parse, so the caller's rule decides what unknown means.
// Every other line, including blank ones and ones that are not a JSON object
// with a "vers", is kept byte-for-byte and in order. changed is false (and out
// is body itself) when nothing was dropped; when every version is dropped out
// is empty.
func FilterIndex(body []byte, hides func(version string, releasedAt time.Time) bool) (out []byte, changed bool) {
	var kept bytes.Buffer
	rest := body
	for len(rest) > 0 {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i+1], rest[i+1:]
		} else {
			rest = nil
		}
		if version, at, ok := indexLineVersion(line); ok && hides(version, at) {
			changed = true
			continue
		}
		kept.Write(line)
	}
	if !changed {
		return body, false
	}
	out = kept.Bytes()
	// A file without a final newline keeps that shape when its last line goes.
	if !bytes.HasSuffix(body, []byte("\n")) {
		out = bytes.TrimSuffix(out, []byte("\n"))
	}
	return out, true
}

// indexLineVersion reads a line's version and pubtime; ok is false for a line
// that is not an index entry.
func indexLineVersion(line []byte) (version string, at time.Time, ok bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return "", time.Time{}, false
	}
	var entry struct {
		Vers    string `json:"vers"`
		PubTime string `json:"pubtime"`
	}
	if json.Unmarshal(line, &entry) != nil || entry.Vers == "" {
		return "", time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, entry.PubTime); err == nil {
		at = t
	}
	return entry.Vers, at, true
}
