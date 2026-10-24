package cveid

import (
	"slices"
	"testing"
)

func TestIDs(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		aliases []string
		want    []string
	}{
		{"primary id", "CVE-2026-1234", nil, []string{"CVE-2026-1234"}},
		{"aliases only", "GHSA-aaaa-bbbb-cccc", []string{"CVE-2026-1234", "CVE-2026-5678"}, []string{"CVE-2026-1234", "CVE-2026-5678"}},
		{"case and space", " cve-2026-1234 ", nil, []string{"CVE-2026-1234"}},
		{"duplicates collapse in first-seen order", "CVE-2026-2", []string{"CVE-2026-1111", "cve-2026-1111", "CVE-2026-22222"}, []string{"CVE-2026-1111", "CVE-2026-22222"}},
		{"junk is dropped", "GHSA-x", []string{"CVE-26-1", "CVE-2026-123", "CVE-2026-1234-5", "CVE-2026-12345x", "", "PYSEC-2024-1"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IDs(tc.id, tc.aliases); !slices.Equal(got, tc.want) {
				t.Errorf("IDs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValid(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"CVE-2026-1234", true},
		{"CVE-2026-106931", true},
		{"CVE-2026-123", false},
		{"cve-2026-1234", false},
		{" CVE-2026-1234", false},
		{"CVE-2026-1234 ", false},
		{"CVE-2026-1234-5", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := Valid(tc.in); got != tc.want {
			t.Errorf("Valid(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
