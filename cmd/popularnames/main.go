// Command popularnames regenerates the snapshots of popular package names that
// the reputation check ships with (internal/typosquat/data/<ecosystem>_top.txt).
//
//	go run ./cmd/popularnames -ecosystem cargo
//	go run ./cmd/popularnames -ecosystem cargo -measure
//
// The snapshots are reviewed files committed to the repository: running it
// rewrites them and the diff is what gets reviewed. -measure writes nothing; it
// indexes the top names and reports how many of the next ranks, which are real
// and unremarkable packages, the check would flag.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/typosquat"
)

func main() {
	var (
		eco     = flag.String("ecosystem", "", "ecosystem to regenerate: "+strings.Join(sourceNames(), ", ")+", or all")
		n       = flag.Int("n", 5000, "how many names to keep")
		out     = flag.String("out", "internal/typosquat/data", "directory the snapshots are written to, and the *_pinned.txt lists are read from")
		measure = flag.Bool("measure", false, "report the false-positive rate on the ranks after the top n, and write nothing")
		show    = flag.Int("show", 15, "with -measure, how many flagged names to print")
		targets = flag.Int("targets", typosquat.DefaultTargetRank, "with -measure, how many of the top names count as imitation targets (0: all)")
		cache   = flag.String("cache", "", "directory to keep what the sources returned in, so a rerun does not fetch it again")
	)
	flag.Parse()
	cacheDir, targetRank = *cache, *targets

	names := []string{*eco}
	if *eco == "all" {
		names = sourceNames()
	}
	ctx := context.Background()
	for _, name := range names {
		src, ok := sources[name]
		if !ok {
			fatalf("unknown ecosystem %q (have %s)", name, strings.Join(sourceNames(), ", "))
		}
		var err error
		if *measure {
			err = measureEcosystem(ctx, name, src, *n, *show, *out)
		} else {
			err = writeSnapshot(ctx, name, src, *n, *out)
		}
		if err != nil {
			fatalf("%s: %v", name, err)
		}
	}
}

var (
	// cacheDir is where list keeps what a source returned; empty keeps nothing.
	cacheDir string
	// targetRank is the index's imitation-target rank while measuring.
	targetRank int
)

// list is src.List through the cache.
func list(ctx context.Context, ecosystem string, src source, c *client, from, n int) ([]ranked, error) {
	file := filepath.Join(cacheDir, fmt.Sprintf("%s-%d-%d.json", ecosystem, from, n))
	if cacheDir != "" {
		if raw, err := os.ReadFile(file); err == nil {
			var out []ranked
			if json.Unmarshal(raw, &out) == nil {
				return out, nil
			}
		}
	}
	out, err := src.List(ctx, c, from, n)
	if err != nil {
		return nil, err
	}
	if cacheDir != "" {
		if raw, err := json.Marshal(out); err == nil {
			_ = os.MkdirAll(cacheDir, 0o755)
			_ = os.WriteFile(file, raw, 0o644)
		}
	}
	return out, nil
}

func sourceNames() []string {
	var names []string
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "popularnames: "+format+"\n", args...)
	os.Exit(1)
}

// pinned reads <dir>/<ecosystem>_pinned.txt: names kept by hand at the head of
// the list whatever their rank, because they are what a squatter goes after (the
// rankings favor packages that are installed as dependencies, so some of the
// best known names rank far down). A missing file pins nothing.
func pinned(dir, ecosystem string) []ranked {
	raw, err := os.ReadFile(filepath.Join(dir, ecosystem+"_pinned.txt"))
	if err != nil {
		return nil
	}
	var out []ranked
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, ranked{Name: line})
		}
	}
	return out
}

// clean drops blank names and names that repeat once normalized, keeping rank order.
func clean(ecosystem string, in []ranked) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range in {
		key := typosquat.Normalize(ecosystem, r.Name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, strings.TrimSpace(r.Name))
	}
	return out
}

func writeSnapshot(ctx context.Context, ecosystem string, src source, n int, dir string) error {
	if src.Max > 0 && n > src.Max {
		n = src.Max
	}
	ranks, err := list(ctx, ecosystem, src, newClient(), 0, n)
	if err != nil {
		return err
	}
	if len(ranks) == 0 {
		return fmt.Errorf("the source returned no names")
	}
	pins := pinned(dir, ecosystem)
	names := clean(ecosystem, append(append([]ranked{}, pins...), ranks...))
	if len(names) > n {
		names = names[:n]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Popular %s package names, most popular first. Generated; do not edit.\n", ecosystem)
	fmt.Fprintf(&b, "# Source: %s\n", src.Description)
	if len(pins) > 0 {
		fmt.Fprintf(&b, "# The %d names in %s_pinned.txt come first, the source's ranking after them.\n", len(pins), ecosystem)
	}
	fmt.Fprintf(&b, "# Generated: %s, %d names. Regenerate with:\n", time.Now().UTC().Format("2006-01-02"), len(names))
	fmt.Fprintf(&b, "#   go run ./cmd/popularnames -ecosystem %s\n", ecosystem)
	for _, name := range names {
		b.WriteString(name)
		b.WriteByte('\n')
	}
	path := filepath.Join(dir, ecosystem+"_top.txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: wrote %d names to %s\n", ecosystem, len(names), path)
	return nil
}

// measureEcosystem indexes the top k names and asks the check about the next k.
// Those are packages nearly as popular as the indexed ones, so the share of them
// it flags is the share of ordinary packages it would refuse or warn about. When
// the source cannot list 2k names, k is half of what it can.
func measureEcosystem(ctx context.Context, ecosystem string, src source, n, show int, dir string) error {
	k := n
	if src.Max > 0 && 2*k > src.Max {
		k = src.Max / 2
	}
	c := newClient()
	ranks, err := list(ctx, ecosystem, src, c, 0, 2*k)
	if err != nil {
		return err
	}
	names := clean(ecosystem, append(pinned(dir, ecosystem), ranks...))
	if len(names) < 2*k {
		k = len(names) / 2
	}
	indexed, held := names[:k], names[k:]
	det := typosquat.NewDetector(typosquat.NewPopularityIndex(map[string][]string{ecosystem: indexed}, typosquat.WithTargetRank(targetRank)))

	var warn, block int
	var flagged []string
	for _, name := range held {
		res, err := det.Detect(ctx, ecosystem, name)
		if err != nil {
			return err
		}
		switch typosquat.Classify(res.Score) {
		case policy.Block:
			block++
			flagged = append(flagged, fmt.Sprintf("block %3d %-40s ~ %s (%s)", res.Score, name, res.Candidate, firstReason(res)))
		case policy.Warn:
			warn++
			flagged = append(flagged, fmt.Sprintf("warn  %3d %-40s ~ %s (%s)", res.Score, name, res.Candidate, firstReason(res)))
		}
	}
	fmt.Printf("%s: indexed the top %d, checked ranks %d to %d: %d blocked (%.2f%%), %d warned (%.2f%%)\n",
		ecosystem, k, k+1, k+len(held), block, pct(block, len(held)), warn, pct(warn, len(held)))
	for i, line := range flagged {
		if i >= show {
			break
		}
		fmt.Println("  " + line)
	}
	return nil
}

func firstReason(r typosquat.Result) string {
	if len(r.Reasons) == 0 {
		return ""
	}
	return r.Reasons[0]
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}
