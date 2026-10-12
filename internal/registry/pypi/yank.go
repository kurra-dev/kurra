package pypi

import "time"

// MarkYanked sets the PEP 592 "yanked" reason of every file of a parsed project
// page (the PEP 691 document model of pypiindex.Parse) for which reason returns
// a message, replacing any reason the upstream gave. reason is called with the
// file name and its PEP 700 upload-time (zero when the page gives none or an
// unparseable one). pip and uv read a yanked file as one to avoid for a range
// and, for an exact pin, print the reason; the file stays listed.
func MarkYanked(doc map[string]any, reason func(filename string, uploadTime time.Time) string) {
	files, ok := doc["files"].([]any)
	if !ok {
		return
	}
	for _, f := range files {
		entry, _ := f.(map[string]any)
		name, _ := entry["filename"].(string)
		var uploaded time.Time
		if s, _ := entry["upload-time"].(string); s != "" {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				uploaded = t
			}
		}
		if msg := reason(name, uploaded); msg != "" {
			entry["yanked"] = msg
		}
	}
}
