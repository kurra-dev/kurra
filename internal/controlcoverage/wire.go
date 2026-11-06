package controlcoverage

import (
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Cell is one control's coverage of one ecosystem, as the API sends it.
type Cell struct {
	Control string `json:"control" enums:"reputation,minimum_age,advisory,license,registry_signature,build_attestation,digest"`
	Name    string `json:"name"`
	Level   string `json:"level" enums:"covered,partial,not_covered"`
	// Cause says why kurra does not use the control: "ecosystem" (the ecosystem
	// has no such mechanism) or "kurra" (it has one and kurra does not use it,
	// a gap). Set when level is not_covered, and when level is partial and one
	// cause explains the part that is not covered.
	Cause string `json:"cause,omitempty" enums:"ecosystem,kurra"`
	// Needs lists what a control that runs depends on besides the ecosystem
	// offering it: "keys" (public keys the tenant registers on the registry),
	// "public_upstream" (only when the upstream is the ecosystem's public
	// registry) and "enterprise" (the check is part of the enterprise build).
	Needs []string `json:"needs,omitempty" enums:"keys,public_upstream,enterprise"`
	// Detail says how the control covers the ecosystem, or why it does not.
	Detail string `json:"detail,omitempty"`
} //@name ControlCoverageEntry

// Row is every control's coverage of one ecosystem.
type Row struct {
	Ecosystem ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	Controls  []Cell              `json:"controls"`
} //@name ControlCoverageEcosystem

// Document is the whole table: one row per ecosystem, in the order of
// registries.Ecosystems, each with its controls in the order of Controls.
type Document struct {
	Data []Row `json:"data"`
	// Hosted is what each ecosystem's hosted registry checks when a file is
	// published, for the controls a hosted registry has (registry_signature
	// and build_attestation). A hosted registry decides these itself, against
	// the keys registered on it; the tenant's signature and attestation
	// policies govern mirrors only.
	Hosted []Row `json:"hosted"`
} //@name ControlCoverage

// Snapshot is the table as the API sends it. Hosted has a row only for
// ecosystems a tenant can host.
func Snapshot() Document {
	doc := Document{Data: make([]Row, 0, len(registries.Ecosystems)), Hosted: make([]Row, 0, len(registries.Ecosystems))}
	for _, eco := range registries.Ecosystems {
		doc.Data = append(doc.Data, rowOf(eco, Controls, For))
		if registries.KindAllowed(eco, registries.KindHosted) {
			doc.Hosted = append(doc.Hosted, rowOf(eco, HostedControls, ForHosted))
		}
	}
	return doc
}

func rowOf(eco ecosystem.Ecosystem, controls []Control, entry func(ecosystem.Ecosystem, Control) Entry) Row {
	row := Row{Ecosystem: eco, Controls: make([]Cell, 0, len(controls))}
	for _, c := range controls {
		e := entry(eco, c)
		cell := Cell{Control: string(c), Name: c.Name(), Level: string(e.Level), Cause: string(e.Cause), Detail: e.Detail}
		for _, n := range e.Needs {
			cell.Needs = append(cell.Needs, string(n))
		}
		row.Controls = append(row.Controls, cell)
	}
	return row
}
