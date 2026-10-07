package maven

import (
	"regexp"
	"strings"
)

// versionEntry matches one <version> element of a versions list with the
// line break and indentation before it, so removing it leaves the rest of
// the document's layout alone.
var versionEntry = regexp.MustCompile(`(\r?\n[ \t]*)?<version>([^<]*)</version>`)

// versionsBlock returns the bounds of the inner text of the <versions>
// element inside <versioning>, which only an artifact-level
// maven-metadata.xml has. ok is false for any other document (group-level
// plugin lists, snapshot metadata).
func versionsBlock(doc string) (start, end int, ok bool) {
	v := strings.Index(doc, "<versioning>")
	if v < 0 {
		return 0, 0, false
	}
	open := strings.Index(doc[v:], "<versions>")
	if open < 0 {
		return 0, 0, false
	}
	start = v + open + len("<versions>")
	closing := strings.Index(doc[start:], "</versions>")
	if closing < 0 {
		return 0, 0, false
	}
	return start, start + closing, true
}

// MetadataVersions returns the versions an artifact-level maven-metadata.xml
// lists, in document order (nil for any other document).
func MetadataVersions(body []byte) []string {
	doc := string(body)
	start, end, ok := versionsBlock(doc)
	if !ok {
		return nil
	}
	var out []string
	for _, m := range versionEntry.FindAllStringSubmatch(doc[start:end], -1) {
		if v := strings.TrimSpace(m[2]); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// FilterMetadata drops the versions of an artifact-level maven-metadata.xml
// that hides reports true for. <latest> and <release> are repointed when
// they name a dropped version: to the last remaining non-SNAPSHOT version in
// document order, or removed when none remains. Everything else in the
// document, unknown elements and formatting included, is kept as it was,
// <lastUpdated> too. changed is false when nothing was dropped (or the body
// is not artifact-level metadata), and out is then body itself.
func FilterMetadata(body []byte, hides func(version string) bool) (out []byte, changed bool) {
	doc := string(body)
	start, end, ok := versionsBlock(doc)
	if !ok {
		return body, false
	}
	removed := map[string]bool{}
	var kept []string
	inner := versionEntry.ReplaceAllStringFunc(doc[start:end], func(entry string) string {
		v := strings.TrimSpace(versionEntry.FindStringSubmatch(entry)[2])
		if v != "" && hides(v) {
			removed[v] = true
			return ""
		}
		kept = append(kept, v)
		return entry
	})
	if len(removed) == 0 {
		return body, false
	}

	repl := ""
	for i := len(kept) - 1; i >= 0; i-- {
		if kept[i] != "" && !strings.HasSuffix(kept[i], "-SNAPSHOT") {
			repl = kept[i]
			break
		}
	}
	res := doc[:start] + inner + doc[end:]
	// latest and release sit in <versioning>, before or after <versions>.
	if vs := strings.Index(res, "<versioning>"); vs >= 0 {
		ve := strings.Index(res[vs:], "</versioning>")
		if ve < 0 {
			ve = len(res) - vs
		}
		section := res[vs : vs+ve]
		for _, tag := range []string{"latest", "release"} {
			section = repointTag(section, tag, removed, repl)
		}
		res = res[:vs] + section + res[vs+ve:]
	}
	return []byte(res), true
}

// repointTag rewrites <tag> in section when it names a removed version:
// to repl, or away entirely when repl is empty.
func repointTag(section, tag string, removed map[string]bool, repl string) string {
	re := regexp.MustCompile(`(\r?\n[ \t]*)?<` + tag + `>([^<]*)</` + tag + `>`)
	return re.ReplaceAllStringFunc(section, func(el string) string {
		m := re.FindStringSubmatch(el)
		if !removed[strings.TrimSpace(m[2])] {
			return el
		}
		if repl == "" {
			return ""
		}
		return m[1] + "<" + tag + ">" + repl + "</" + tag + ">"
	})
}
