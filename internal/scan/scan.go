// Package scan defines Scanner, which inspects an artifact and produces
// Findings for policy.Evaluator.
package scan

import (
	"context"
	"io"
)

// Severity ranks a Finding by how serious it is.
type Severity int

const (
	SeverityInfo Severity = iota
	SeverityLow
	SeverityMedium
	SeverityHigh
	SeverityCritical
)

// Finding is a single issue surfaced by a Scanner, e.g. a known CVE, a
// disallowed license, or an anomaly flagged by internal/ai.
type Finding struct {
	Source    string // which Scanner produced this, e.g. "vuln-db", "license", "ai-risk"
	Severity  Severity
	Summary   string
	Reference string // CVE ID, license SPDX identifier, advisory URL, ...
}

// Report is the aggregate result of running one or more Scanners over an
// artifact.
type Report struct {
	Findings []Finding
}

// Scanner inspects artifact content read from r and returns any findings.
// Implementations must not assume they can seek r; callers that need the
// bytes again after scanning should tee the stream.
type Scanner interface {
	// Name identifies the scanner, e.g. "vuln-db", "sbom", "license".
	Name() string

	Scan(ctx context.Context, r io.Reader) (Report, error)
}
