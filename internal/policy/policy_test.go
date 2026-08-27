package policy

import (
	"context"
	"testing"

	"github.com/therealgambo/cachegate/internal/scan"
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
