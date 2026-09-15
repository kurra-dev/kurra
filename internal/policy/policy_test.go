package policy

import (
	"context"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/scan"
)

func TestSeverityThreshold(t *testing.T) {
	p := SeverityThreshold{MaxSeverity: scan.SeverityMedium}

	cases := []struct {
		name     string
		findings []scan.Finding
		want     Decision
	}{
		{"no findings", nil, Allow},
		{"below threshold", []scan.Finding{{Severity: scan.SeverityLow}}, Allow},
		{"above threshold", []scan.Finding{{Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"}}, Block},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := p.Evaluate(context.Background(), scan.Report{Findings: tc.findings})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v.Decision != tc.want {
				t.Errorf("got %v, want %v", v.Decision, tc.want)
			}
		})
	}
}

func severityPtr(s scan.Severity) *scan.Severity { return &s }

func TestSeverityThreshold_Quarantine(t *testing.T) {
	p := SeverityThreshold{
		MaxSeverity:        scan.SeverityHigh,
		QuarantineSeverity: severityPtr(scan.SeverityMedium),
	}

	cases := []struct {
		name     string
		findings []scan.Finding
		want     Decision
		reasons  []string
	}{
		{"no findings", nil, Allow, nil},
		{"below quarantine threshold", []scan.Finding{{Severity: scan.SeverityLow}}, Allow, nil},
		{
			"between quarantine and max severity",
			[]scan.Finding{{Severity: scan.SeverityMedium, Summary: "CVE-2026-0002"}},
			Quarantine,
			[]string{"CVE-2026-0002"},
		},
		{
			"at max severity quarantines, does not block",
			[]scan.Finding{{Severity: scan.SeverityHigh, Summary: "CVE-2026-0003"}},
			Quarantine,
			[]string{"CVE-2026-0003"},
		},
		{
			"above max severity blocks",
			[]scan.Finding{{Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"}},
			Block,
			[]string{"CVE-2026-0001"},
		},
		{
			"block wins over a lower-tier quarantine finding in the same report",
			[]scan.Finding{
				{Severity: scan.SeverityMedium, Summary: "CVE-2026-0002"},
				{Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"},
			},
			Block,
			[]string{"CVE-2026-0001"},
		},
		{
			"multiple tiers: most severe decision wins, reasons match that tier",
			[]scan.Finding{
				{Severity: scan.SeverityLow, Summary: "CVE-2026-0004"},
				{Severity: scan.SeverityMedium, Summary: "CVE-2026-0002"},
				{Severity: scan.SeverityHigh, Summary: "CVE-2026-0003"},
			},
			Quarantine,
			[]string{"CVE-2026-0002", "CVE-2026-0003"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := p.Evaluate(context.Background(), scan.Report{Findings: tc.findings})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v.Decision != tc.want {
				t.Errorf("got decision %v, want %v", v.Decision, tc.want)
			}
			if !slices.Equal(v.Reasons, tc.reasons) {
				t.Errorf("got reasons %v, want %v", v.Reasons, tc.reasons)
			}
		})
	}
}

// TestSeverityThreshold_QuarantineUnsetMatchesOldBehavior re-runs the
// original table with QuarantineSeverity left nil, confirming zero-value
// back-compat: the quarantine tier is invisible unless configured.
func TestSeverityThreshold_QuarantineUnsetMatchesOldBehavior(t *testing.T) {
	p := SeverityThreshold{MaxSeverity: scan.SeverityMedium}

	cases := []struct {
		name     string
		findings []scan.Finding
		want     Decision
	}{
		{"no findings", nil, Allow},
		{"below threshold", []scan.Finding{{Severity: scan.SeverityLow}}, Allow},
		{"above threshold", []scan.Finding{{Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"}}, Block},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := p.Evaluate(context.Background(), scan.Report{Findings: tc.findings})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v.Decision != tc.want {
				t.Errorf("got %v, want %v", v.Decision, tc.want)
			}
		})
	}
}
