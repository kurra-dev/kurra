package typosquat

import (
	"embed"
	"strings"
)

//go:embed data/*_top.txt
var seedFiles embed.FS

// LoadEmbeddedSeed returns the lists of popular package names that ship in the
// binary, per ecosystem: one data/<ecosystem>_top.txt each, most popular first.
// Most are snapshots generated from the registry's own ranking (see
// cmd/popularnames); an ecosystem with no file has no list, which
// PopularityIndex.Has reports.
func LoadEmbeddedSeed() map[string][]string {
	entries, err := seedFiles.ReadDir("data")
	if err != nil {
		panic("typosquat: embedded data is unreadable: " + err.Error())
	}
	out := make(map[string][]string, len(entries))
	for _, e := range entries {
		ecosystem, ok := strings.CutSuffix(e.Name(), "_top.txt")
		if !ok {
			continue
		}
		raw, err := seedFiles.ReadFile("data/" + e.Name())
		if err != nil {
			panic("typosquat: embedded " + e.Name() + " is unreadable: " + err.Error())
		}
		out[ecosystem] = parseSeed(string(raw))
	}
	return out
}

// parseSeed reads one name per line, ignoring blank lines and #-comments
// — see the header of any data/*_top.txt for the format.
func parseSeed(raw string) []string {
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, l)
	}
	return out
}
