package ecosystems

import (
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

// controlColumns maps the columns of the control-coverage table to the
// capability whose scenarios exercise that control.
var controlColumns = map[string]engine.Capability{
	"Name reputation":     engine.CapTyposquat,
	"Minimum release age": engine.CapReleaseTime,
	"Advisory blocking":   engine.CapAdvisory,
	"License policy":      engine.CapLicense,
	"Registry signature":  engine.CapRegistrySignature,
	"Build attestation":   engine.CapAttestation,
}

// TestAdaptersClaimWhatTheCoverageTableSays holds each adapter to the table in
// docs/gateway/controls.md: an ecosystem a control covers, wholly or in part,
// has that control's scenarios run against it, and one it does not cover does
// not claim them.
func TestAdaptersClaimWhatTheCoverageTableSays(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/gateway/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(doc), "<!-- controlcoverage:begin -->")
	if !ok {
		t.Fatal("the controls document has no coverage table")
	}
	table, _, _ = strings.Cut(table, "<!-- controlcoverage:end -->")

	var header []string
	rows := map[string][]string{}
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		switch {
		case header == nil && cells[0] == "Ecosystem":
			header = cells
		case header != nil && len(cells) == len(header) && !strings.HasPrefix(cells[0], "-") && !strings.HasPrefix(cells[0], ":"):
			rows[cells[0]] = cells
		}
	}
	if len(rows) == 0 {
		t.Fatal("the coverage table has no rows")
	}

	for _, a := range All() {
		eco, _ := a.Mirror()
		row, ok := rows[eco]
		if !ok {
			t.Errorf("%s: no row in the coverage table", eco)
			continue
		}
		for col, mark := range row {
			capability, tracked := controlColumns[header[col]]
			if !tracked {
				continue
			}
			// A control covered in part (○) reaches some shapes of an ecosystem's
			// registries and not others, and an adapter exercises the shape it
			// drives, so it may claim the control or not.
			if mark == "○" {
				continue
			}
			// Covered is the full mark only: a control that does not run is a dash
			// (the ecosystem has no such mechanism) or a cross (it has one and
			// kurra does not use it), and neither has scenarios to run.
			covered := mark == "●"
			if covered != a.Supports(capability) {
				t.Errorf("%s: the table marks %q %q but the adapter's support for %s is %v", eco, header[col], mark, capability, a.Supports(capability))
			}
		}
	}
}
