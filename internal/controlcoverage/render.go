package controlcoverage

import (
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Markers bracket the generated text in a document. TestDocsMatchTable keeps
// what lies between them equal to what Matrix and ForEcosystem write.
const (
	BeginMarker = "<!-- controlcoverage:begin -->"
	EndMarker   = "<!-- controlcoverage:end -->"
)

const generatedNote = "Generated from `internal/controlcoverage`. Change that table, not this text."

// symbol is the one character a table cell shows. A control that kurra does
// not use is a dash when the ecosystem has no such mechanism, and a cross when
// it has one: the dash is nothing to do, the cross is a gap.
func symbol(e Entry) string {
	switch e.Level {
	case Covered:
		return "●"
	case Partial:
		return "○"
	}
	if e.Cause == KurraLacks {
		return "✕"
	}
	return "—"
}

func word(e Entry) string {
	switch e.Level {
	case Covered:
		return "Covered"
	case Partial:
		switch e.Cause {
		case KurraLacks:
			return "Partial, the rest a gap"
		case EcosystemLacks:
			return "Partial, the rest not offered"
		}
		return "Partial"
	}
	switch e.Cause {
	case KurraLacks:
		return "Gap"
	case EcosystemLacks:
		return "Not offered"
	}
	return "Not covered"
}

func needs(e Entry) string {
	names := make([]string, 0, len(e.Needs))
	for _, n := range e.Needs {
		names = append(names, n.Name())
	}
	return strings.Join(names, ", ")
}

// statusLegend answers, for every mark, the two questions a cell stands for.
const statusLegend = `| Mark | Ecosystem offers it | kurra uses it | Meaning |
| :-: | :-: | :-: | --- |
| ● | Yes | Yes | **Covered.** kurra checks it. |
| ○ | Yes | In part | **Partial.** kurra checks part of it; the detail says which. |
| ✕ | Yes | No | **Gap.** The ecosystem has the mechanism and kurra does not use it. |
| — | No | | **Not offered.** The ecosystem has no such mechanism, so there is nothing to check. |

A setting for a control does nothing where the mark is ✕ or —.
`

// scopeLegend says what a mirror and a hosted registry are, because the two
// are checked differently.
const scopeLegend = "A **mirror** caches an upstream registry, and kurra checks what the upstream publishes. " +
	"A **hosted** registry is one kurra is the origin of, and kurra checks what is published to it, against keys registered on that registry."

// kindsLegend names the three kinds of evidence the signature and attestation
// columns hold. One policy judges the first two, so they share a column.
const kindsLegend = `Three kinds of evidence are checked. One policy judges the first two, so they share the Registry signature column, and each entry's detail names its kind.

- **Registry signature**: made by whoever runs the registry, over its metadata or its index.
- **Package signature**: made by the publisher or the distribution, over a package or its checksums.
- **Build attestation**: a signed statement of how a file was built. The provenance it carries (repository, ref, workflow, run) is covered wherever an attestation is.
`

// needsLegend explains the Needs column of an ecosystem's page.
const needsLegend = "An entry can need something first, named in the Needs column of the ecosystem's page: " +
	"**Keys you register** (public keys the tenant registers on the registry; nothing is judged until one is), " +
	"**Public upstream** (only when the upstream is the ecosystem's public registry), and " +
	"**Enterprise** (the check is part of the enterprise build)."

// resultLegend says what is done with a signature or attestation result.
const resultLegend = "A mirror records the result of a signature or attestation check in every build. " +
	"Refusing a file on it is a policy: the tenant's registry signature and build attestation policies for a mirror (enterprise), a hosted registry's own settings for a hosted one."

// shortLegend is the legend an ecosystem's page repeats, with a link to the
// whole one.
const shortLegend = "● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). " +
	"The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.\n"

// Matrix is the coverage of every ecosystem, one row each, as a markdown
// table with a legend.
func Matrix() string {
	var b strings.Builder
	b.WriteString(generatedNote + "\n\n")
	b.WriteString(scopeLegend + "\n\n")
	b.WriteString("| Ecosystem |")
	for _, c := range Controls {
		b.WriteString(" " + c.Name() + " |")
	}
	b.WriteString("\n| --- |")
	for range Controls {
		b.WriteString(" :-: |")
	}
	b.WriteString("\n")
	for _, eco := range ecosystem.All {
		b.WriteString("| " + string(eco) + " |")
		for _, c := range Controls {
			b.WriteString(" " + symbol(For(eco, c)) + " |")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n" + statusLegend + "\n" + kindsLegend + "\n" + needsLegend + "\n\n" + resultLegend + "\n")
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
	for _, eco := range ecosystem.HostedCapable() {
		b.WriteString("| " + string(eco) + " |")
		for _, c := range HostedControls {
			b.WriteString(" " + symbol(ForHosted(eco, c)) + " |")
		}
		b.WriteString("\n")
	}
	return b.String()
}

const hostedNote = "A hosted registry checks these when a file is published, against the keys registered on that registry. " +
	"The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry."

// ForEcosystem is the coverage of one ecosystem, one row per control, with
// what each needs and the detail that says how it is covered or why it is not.
func ForEcosystem(eco ecosystem.Ecosystem) string {
	var b strings.Builder
	b.WriteString(generatedNote + "\n\n")
	b.WriteString("A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.\n\n")
	b.WriteString("| Control | Coverage | Needs | Detail |\n| --- | --- | --- | --- |\n")
	for _, c := range Controls {
		e := For(eco, c)
		b.WriteString("| " + c.Name() + " | " + symbol(e) + " " + word(e) + " | " + needs(e) + " | " + e.Detail + " |\n")
	}
	b.WriteString("\n### Hosted registry\n\n")
	if !registries.KindAllowed(eco, registries.KindHosted) {
		b.WriteString("kurra has no hosted " + string(eco) + " registries: " + string(eco) + " registries can only be mirrors.\n")
	} else {
		b.WriteString(hostedNote + "\n\n")
		b.WriteString("| Control | Coverage | Needs | Detail |\n| --- | --- | --- | --- |\n")
		for _, c := range HostedControls {
			e := ForHosted(eco, c)
			b.WriteString("| " + c.Name() + " | " + symbol(e) + " " + word(e) + " | " + needs(e) + " | " + e.Detail + " |\n")
		}
	}
	b.WriteString("\n" + shortLegend)
	return b.String()
}
