package controlcoverage

import (
	"strings"

	"github.com/kurra-dev/kurra/internal/registries"
)

// Markers bracket the generated text in a document. TestDocsMatchTable keeps
// what lies between them equal to what Matrix and ForEcosystem write.
const (
	BeginMarker = "<!-- controlcoverage:begin -->"
	EndMarker   = "<!-- controlcoverage:end -->"
)

const generatedNote = "Generated from `internal/controlcoverage`. Change that table, not this text."

func symbol(l Level) string {
	switch l {
	case Covered:
		return "●"
	case Partial:
		return "○"
	}
	return "—"
}

func word(l Level) string {
	switch l {
	case Covered:
		return "Covered"
	case Partial:
		return "Partial"
	}
	return "Not covered"
}

// Matrix is the coverage of every ecosystem, one row each, as a markdown
// table with a legend.
func Matrix() string {
	var b strings.Builder
	b.WriteString(generatedNote + "\n\n")
	b.WriteString("| Ecosystem |")
	for _, c := range Controls {
		b.WriteString(" " + c.Name() + " |")
	}
	b.WriteString("\n| --- |")
	for range Controls {
		b.WriteString(" :-: |")
	}
	b.WriteString("\n")
	for _, name := range registries.Ecosystems {
		b.WriteString("| " + name + " |")
		for _, c := range Controls {
			b.WriteString(" " + symbol(For(name, c).Level) + " |")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n● covered, ○ covered in part, — not covered. A setting for a control does nothing in an ecosystem it does not cover.\n")
	b.WriteString("\n### Hosted registries\n\n")
	b.WriteString(hostedNote + "\n\n")
	b.WriteString("| Ecosystem |")
	for _, c := range HostedControls {
		b.WriteString(" " + c.Name() + " |")
	}
	b.WriteString("\n| --- |")
	for range HostedControls {
		b.WriteString(" :-: |")
	}
	b.WriteString("\n")
	for _, name := range registries.Ecosystems {
		b.WriteString("| " + name + " |")
		for _, c := range HostedControls {
			b.WriteString(" " + symbol(ForHosted(name, c).Level) + " |")
		}
		b.WriteString("\n")
	}
	return b.String()
}

const hostedNote = "A hosted registry checks these when a file is published, against the keys registered on that registry. " +
	"The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry."

// ForEcosystem is the coverage of one ecosystem, one row per control, with
// the detail that says how it is covered or why it is not.
func ForEcosystem(ecosystem string) string {
	var b strings.Builder
	b.WriteString(generatedNote + "\n\n")
	b.WriteString("| Control | Coverage | Detail |\n| --- | --- | --- |\n")
	for _, c := range Controls {
		e := For(ecosystem, c)
		b.WriteString("| " + c.Name() + " | " + symbol(e.Level) + " " + word(e.Level) + " | " + e.Detail + " |\n")
	}
	b.WriteString("\n### Hosted registry\n\n" + hostedNote + "\n\n")
	b.WriteString("| Control | Coverage | Detail |\n| --- | --- | --- |\n")
	for _, c := range HostedControls {
		e := ForHosted(ecosystem, c)
		b.WriteString("| " + c.Name() + " | " + symbol(e.Level) + " " + word(e.Level) + " | " + e.Detail + " |\n")
	}
	return b.String()
}
