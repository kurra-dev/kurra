package controlcoverage

import "github.com/kurra-dev/kurra/internal/registries"

// Cell is one control's coverage of one ecosystem, as the API sends it.
type Cell struct {
	Control string `json:"control" enums:"reputation,minimum_age,advisory,license,registry_signature,build_attestation"`
	Name    string `json:"name"`
	Level   string `json:"level" enums:"covered,partial,not_covered"`
	// Detail says how the control covers the ecosystem, or why it does not.
	Detail string `json:"detail,omitempty"`
} //@name ControlCoverageEntry

// Row is every control's coverage of one ecosystem.
type Row struct {
	Ecosystem string `json:"ecosystem"`
	Controls  []Cell `json:"controls"`
} //@name ControlCoverageEcosystem

// Document is the whole table: one row per ecosystem, in the order of
// registries.Ecosystems, each with its controls in the order of Controls.
type Document struct {
	Data []Row `json:"data"`
} //@name ControlCoverage

// Snapshot is the table as the API sends it.
func Snapshot() Document {
	doc := Document{Data: make([]Row, 0, len(registries.Ecosystems))}
	for _, eco := range registries.Ecosystems {
		row := Row{Ecosystem: eco, Controls: make([]Cell, 0, len(Controls))}
		for _, c := range Controls {
			e := For(eco, c)
			row.Controls = append(row.Controls, Cell{Control: string(c), Name: c.Name(), Level: string(e.Level), Detail: e.Detail})
		}
		doc.Data = append(doc.Data, row)
	}
	return doc
}
