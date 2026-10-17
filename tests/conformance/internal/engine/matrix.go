package engine

import (
	"fmt"
	"slices"
	"strings"
)

// Scenario is one reusable behaviour check, written against logical
// fixtures and operations so every ecosystem adapter can run it.
type Scenario struct {
	Name        string
	Category    string
	Description string
	// Needs are capabilities the adapter must support; otherwise the cell
	// is skipped.
	Needs []Capability
	// Unless are capabilities that make the scenario meaningless; an adapter
	// that supports one skips the cell.
	Unless []Capability
	// Serial scenarios run one at a time, after the parallel ones, because
	// they are sensitive to machine load (timeouts).
	Serial bool
	// Profile names the kurra build/configuration the scenario needs (see
	// stack.Profiles); empty is the default OSS stack. Cells whose profile
	// cannot be built here are skipped.
	Profile string
	// AllowDirect exempts the scenario from the invariants every other one
	// is checked against afterwards: no request reached a real registry
	// hostname and no credential reached a non-proxy host. Only the control
	// scenario that deliberately bypasses the proxy sets it.
	AllowDirect bool
	Run         func(c *Ctx)
}

// Cell is one point in the ecosystem x client x version x scenario matrix.
type Cell struct {
	Adapter  Adapter
	Client   ClientSpec
	Scenario *Scenario
	// Skip, when set, is why the cell will not run.
	Skip string
}

// ID is a stable name such as "npm/npm@11/cache-hit".
func (c Cell) ID() string {
	return fmt.Sprintf("%s/%s@%s/%s", c.Client.Ecosystem, c.Client.Client, c.Client.Version, c.Scenario.Name)
}

// Filter narrows a matrix. Empty fields match everything; entries within a
// field are alternatives.
type Filter struct {
	Ecosystems []string
	Clients    []string
	Versions   []string
	Scenarios  []string
	Categories []string
}

func matches(list []string, v string) bool {
	return len(list) == 0 || slices.Contains(list, v)
}

// Matrix expands adapters x clients x scenarios, applies f, and marks cells
// whose adapter lacks a needed capability as skipped. Cells are ordered by
// ecosystem, client, version, then scenario registration order.
func Matrix(adapters []Adapter, scenarios []*Scenario, f Filter) []Cell {
	var cells []Cell
	for _, a := range adapters {
		if !matches(f.Ecosystems, a.Name()) {
			continue
		}
		for _, cl := range a.Clients() {
			if !matches(f.Clients, cl.Client) || !matches(f.Versions, cl.Version) {
				continue
			}
			for _, s := range scenarios {
				if !matches(f.Scenarios, s.Name) || !matches(f.Categories, s.Category) {
					continue
				}
				cell := Cell{Adapter: a, Client: cl, Scenario: s}
				var missing []string
				for _, need := range s.Needs {
					if !a.Supports(need) {
						missing = append(missing, string(need))
					}
				}
				if len(missing) > 0 {
					cell.Skip = "client lacks capability: " + strings.Join(missing, ", ")
				}
				for _, not := range s.Unless {
					if a.Supports(not) {
						cell.Skip = "not applicable: the registry has capability " + string(not)
					}
				}
				cells = append(cells, cell)
			}
		}
	}
	return cells
}
