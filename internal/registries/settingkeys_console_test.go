package registries_test

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

var update = flag.Bool("update", false, "rewrite the console's setting keys table")

// consoleKeys is the table as the console reads it: it sends back a registry's
// settings whole, so it drops the keys the server would refuse. The console is
// embedded in the same binary, so it cannot be older than the server.
const consoleKeys = "../../web/src/app/screens/registry-common/setting-keys.gen.json"

// The console's table is written from SettingKeys.
func TestConsoleSettingKeysMatchTheTable(t *testing.T) {
	table := map[string]map[string][]string{}
	for _, s := range allShapes() {
		if table[string(s.ecosystem)] == nil {
			table[string(s.ecosystem)] = map[string][]string{}
		}
		table[string(s.ecosystem)][string(s.kind)] = append([]string{}, registries.SettingKeys(s.ecosystem, s.kind)...)
	}
	want, err := json.MarshalIndent(table, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')

	got, err := os.ReadFile(consoleKeys)
	if err == nil && string(got) == string(want) {
		return
	}
	if !*update {
		t.Fatalf("%s is out of step with registries.SettingKeys; run go test ./internal/registries -run TestConsoleSettingKeysMatchTheTable -update", consoleKeys)
	}
	if err := os.WriteFile(consoleKeys, want, 0o644); err != nil {
		t.Fatal(err)
	}
}
