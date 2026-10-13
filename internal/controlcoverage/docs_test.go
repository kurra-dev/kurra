package controlcoverage_test

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/registries"
)

var update = flag.Bool("update", false, "rewrite the generated coverage text in the docs and the console's snapshot")

const (
	docsDir = "../../docs"
	// consoleSnapshot is the table as the API sends it, which the console
	// imports; it is embedded in the same binary, so it cannot be older than
	// the server.
	consoleSnapshot = "../../web/src/app/lib/control-coverage.gen.json"
)

// block is the text between the markers, markers included.
func block(text string) string {
	return controlcoverage.BeginMarker + "\n" + text + controlcoverage.EndMarker
}

// replaceBlock swaps the marked block of doc for want. ok is false when doc
// has no markers.
func replaceBlock(doc, want string) (out string, ok bool) {
	begin := strings.Index(doc, controlcoverage.BeginMarker)
	end := strings.Index(doc, controlcoverage.EndMarker)
	if begin < 0 || end < begin {
		return doc, false
	}
	return doc[:begin] + want + doc[end+len(controlcoverage.EndMarker):], true
}

// check holds the marked block of path to text, or rewrites it with -update.
// A page that has no block yet gets one at its end when appendIfMissing.
func check(t *testing.T, path, text string, appendIfMissing bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, want := string(raw), block(text)
	out, ok := replaceBlock(doc, want)
	if !ok {
		if !appendIfMissing || !*update {
			t.Errorf("%s has no %s ... %s block; run go test ./internal/controlcoverage -run TestDocsMatchTable -update", path, controlcoverage.BeginMarker, controlcoverage.EndMarker)
			return
		}
		out = strings.TrimRight(doc, "\n") + "\n\n## Control coverage\n\n" + want + "\n"
	}
	if out == doc {
		return
	}
	if !*update {
		t.Errorf("%s is out of step with internal/controlcoverage; run go test ./internal/controlcoverage -run TestDocsMatchTable -update", path)
		return
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The docs state which ecosystems each control covers, and say what the code
// says: they are written from the same table.
func TestDocsMatchTable(t *testing.T) {
	check(t, filepath.Join(docsDir, "gateway", "controls.md"), controlcoverage.Matrix(), false)
	for _, eco := range registries.Ecosystems {
		check(t, filepath.Join(docsDir, eco, "README.md"), controlcoverage.ForEcosystem(eco), true)
	}
}

// The console reads the table from a file written from it.
func TestConsoleSnapshotMatchesTable(t *testing.T) {
	want, err := json.MarshalIndent(controlcoverage.Snapshot(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')

	got, err := os.ReadFile(consoleSnapshot)
	if err == nil && string(got) == string(want) {
		return
	}
	if !*update {
		t.Fatalf("%s is out of step with internal/controlcoverage; run go test ./internal/controlcoverage -run TestConsoleSnapshotMatchesTable -update", consoleSnapshot)
	}
	if err := os.WriteFile(consoleSnapshot, want, 0o644); err != nil {
		t.Fatal(err)
	}
}
