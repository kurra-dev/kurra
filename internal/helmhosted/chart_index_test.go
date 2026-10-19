package helmhosted

import "testing"

// A metadata value that does not read back as itself (a string that a YAML
// reader resolves to a non-string, which breaks Helm's loader) is refused; a
// legitimate chart, including a structured import-values, is kept.
func TestIndexEntryOf_RoundTripsOrRefuses(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"apiVersion": "v2", "name": "ok", "version": "1.0.0"}
	}
	with := func(deps []any) map[string]any {
		m := base()
		m["dependencies"] = []any{map[string]any{"name": "d", "repository": "", "import-values": deps}}
		return m
	}
	for name, raw := range map[string]map[string]any{
		"inf string":     with([]any{".inf"}),
		"nan string":     with([]any{".nan"}),
		"neg inf string": with([]any{"-.inf"}),
		"nested nan":     with([]any{map[string]any{"child": ".nan", "parent": "x"}}),
	} {
		if _, err := indexEntryOf(raw); err == nil {
			t.Errorf("%s: indexEntryOf accepted metadata that does not survive the index", name)
		}
	}
	for name, raw := range map[string]map[string]any{
		"plain chart":             base(),
		"structured importvalues": with([]any{map[string]any{"child": "c", "parent": "p"}}),
	} {
		if _, err := indexEntryOf(raw); err != nil {
			t.Errorf("%s: indexEntryOf refused a legitimate chart: %v", name, err)
		}
	}
}
