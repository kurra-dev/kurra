package osv

import "testing"

func TestCVSS3BaseScore(t *testing.T) {
	cases := []struct {
		vector string
		want   float64
	}{
		// Well-known reference vectors (NVD calculator examples).
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", 9.8},
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N", 6.1},
		{"CVSS:3.1/AV:L/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N", 1.8},
		{"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:N", 0.0},
	}
	for _, tc := range cases {
		got, ok := cvss3BaseScore(tc.vector)
		if !ok {
			t.Fatalf("cvss3BaseScore(%q): not parsed", tc.vector)
		}
		if got != tc.want {
			t.Errorf("cvss3BaseScore(%q) = %v, want %v", tc.vector, got, tc.want)
		}
	}
}

func TestCVSS3BaseScore_Unparseable(t *testing.T) {
	if _, ok := cvss3BaseScore("garbage"); ok {
		t.Fatal("expected ok=false for a vector missing required metrics")
	}
}

func TestSeverityLabel(t *testing.T) {
	cases := []struct {
		name string
		in   []Severity
		want string
	}{
		{"no severity at all", nil, "info"},
		{"critical CVSS v3", []Severity{{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}}, "critical"},
		{"moderate CVSS v3", []Severity{{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"}}, "moderate"},
		{"unrecognized type falls back honestly", []Severity{{Type: "CVSS_V4", Score: "whatever"}}, "moderate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SeverityLabel(tc.in); got != tc.want {
				t.Errorf("SeverityLabel() = %q, want %q", got, tc.want)
			}
		})
	}
}
