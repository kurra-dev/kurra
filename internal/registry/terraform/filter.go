package terraform

import "time"

// FilterVersions removes from a provider's or module's version list the
// versions hides reports true for, and reports whether it removed any. A
// provider's document lists them under "versions"; a module's lists them under
// each of "modules". Anything else is left as it is. releasedAt is the zero
// time: these documents give no publish times.
func FilterVersions(doc map[string]any, hides func(version string, releasedAt time.Time) bool) bool {
	changed := false
	if list, ok := doc["versions"].([]any); ok {
		kept, c := filterVersionList(list, hides)
		doc["versions"], changed = kept, changed || c
	}
	if modules, ok := doc["modules"].([]any); ok {
		for _, m := range modules {
			mod, ok := m.(map[string]any)
			if !ok {
				continue
			}
			if list, ok := mod["versions"].([]any); ok {
				kept, c := filterVersionList(list, hides)
				mod["versions"], changed = kept, changed || c
			}
		}
	}
	return changed
}

func filterVersionList(list []any, hides func(string, time.Time) bool) ([]any, bool) {
	kept := make([]any, 0, len(list))
	for _, item := range list {
		if entry, ok := item.(map[string]any); ok {
			if v, ok := entry["version"].(string); ok && hides(v, time.Time{}) {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept, len(kept) != len(list)
}

// Versions lists the versions of a provider's or module's version document, for
// a caller that needs publish times for them.
func Versions(doc map[string]any) []string {
	var out []string
	collect := func(list []any) {
		for _, item := range list {
			if entry, ok := item.(map[string]any); ok {
				if v, ok := entry["version"].(string); ok {
					out = append(out, v)
				}
			}
		}
	}
	if list, ok := doc["versions"].([]any); ok {
		collect(list)
	}
	if modules, ok := doc["modules"].([]any); ok {
		for _, m := range modules {
			if mod, ok := m.(map[string]any); ok {
				if list, ok := mod["versions"].([]any); ok {
					collect(list)
				}
			}
		}
	}
	return out
}
