package pypi

import (
	"strings"
	"time"
)

// FilterIndex removes from a parsed project page (the PEP 691 document model
// of pypiindex.Parse) every file hides reports true for, called with the
// file name and its PEP 700 upload-time (zero when the page gives none or an
// unparseable one). A PEP 700 "versions" entry is dropped once all of its
// files are hidden; every other field is left as it was.
func FilterIndex(doc map[string]any, hides func(filename string, uploadTime time.Time) bool) {
	files, ok := doc["files"].([]any)
	if !ok {
		return
	}
	kept := make([]any, 0, len(files))
	var keptNames, hiddenNames []string
	for _, f := range files {
		entry, _ := f.(map[string]any)
		name, _ := entry["filename"].(string)
		var uploaded time.Time
		if s, _ := entry["upload-time"].(string); s != "" {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				uploaded = t
			}
		}
		if hides(name, uploaded) {
			hiddenNames = append(hiddenNames, name)
			continue
		}
		kept = append(kept, f)
		keptNames = append(keptNames, name)
	}
	if len(hiddenNames) == 0 {
		return
	}
	doc["files"] = kept

	versions, ok := doc["versions"].([]any)
	if !ok {
		return
	}
	outVersions := make([]any, 0, len(versions))
	for _, v := range versions {
		s, isStr := v.(string)
		if isStr && anyFileOfVersion(hiddenNames, s) && !anyFileOfVersion(keptNames, s) {
			continue
		}
		outVersions = append(outVersions, v)
	}
	doc["versions"] = outVersions
}

// anyFileOfVersion reports whether one of names is a distribution of
// version: a wheel carries it as its second dash-separated field, an sdist
// as the last.
func anyFileOfVersion(names []string, version string) bool {
	if version == "" {
		return false
	}
	for _, n := range names {
		if fileVersion(n) == version {
			return true
		}
	}
	return false
}

func fileVersion(name string) string {
	if base, ok := strings.CutSuffix(name, ".whl"); ok {
		parts := strings.Split(base, "-")
		if len(parts) == 5 || len(parts) == 6 {
			return parts[1]
		}
		return ""
	}
	for _, ext := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tgz", ".zip", ".egg", ".exe", ".msi", ".rpm"} {
		if base, ok := strings.CutSuffix(name, ext); ok {
			if i := strings.LastIndex(base, "-"); i >= 0 {
				return base[i+1:]
			}
		}
	}
	return ""
}
