package policy

import (
	"context"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/scan"
)

func TestSeverityThreshold(t *testing.T) {
	p := SeverityThreshold{BlockSeverity: scan.SeverityHigh}

	cases := []struct {
		name     string
		findings []scan.Finding
		want     Decision
		reasons  []string
	}{
		{"no findings", nil, Allow, nil},
		{"below threshold", []scan.Finding{{Severity: scan.SeverityMedium, Summary: "CVE-2026-0002"}}, Allow, nil},
		{
			"at threshold blocks",
			[]scan.Finding{{Severity: scan.SeverityHigh, Summary: "CVE-2026-0003"}},
			Block,
			[]string{"CVE-2026-0003"},
		},
		{
			"reasons list only findings at or above the threshold",
			[]scan.Finding{
				{Severity: scan.SeverityLow, Summary: "CVE-2026-0004"},
				{Severity: scan.SeverityHigh, Summary: "CVE-2026-0003"},
				{Severity: scan.SeverityCritical, Summary: "CVE-2026-0001"},
			},
			Block,
			[]string{"CVE-2026-0003", "CVE-2026-0001"},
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
