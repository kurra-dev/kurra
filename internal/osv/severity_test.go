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

func TestCVSS4Score(t *testing.T) {
	cases := []struct {
		vector string
		want   float64
	}{
		// FIRST CVSS v4.0 examples (first.org/cvss/v4.0/examples).
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:H/SI:H/SA:H", 10.0},                      // CVE-2024-23897
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N", 9.3},                       // CVE-2022-26134
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:L/UI:N/VC:H/VI:N/VA:N/SC:N/SI:N/SA:N", 7.1},                       // CVE-2023-30545
		{"CVSS:4.0/AV:L/AC:L/AT:P/PR:L/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N", 7.3},                       // CVE-2022-41741
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:A/VC:N/VI:N/VA:N/SC:L/SI:L/SA:N", 5.1},                       // CVE-2022-21830
		{"CVSS:4.0/AV:L/AC:L/AT:N/PR:N/UI:A/VC:L/VI:N/VA:N/SC:N/SI:N/SA:N", 4.6},                       // CVE-2021-44714
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:N/VI:N/VA:N/SC:N/SI:L/SA:N/E:U/CR:L/IR:L/AR:L", 2.7},    // CVE-2023-20245 BTE
		{"CVSS:4.0/AV:N/AC:L/AT:N/PR:L/UI:N/VC:N/VI:N/VA:N/SC:H/SI:L/SA:H/E:U/MAV:A/R:U/V:C", 2.4},     // CVE-2023-20048 BTE
		{"CVSS:4.0/AV:L/AC:L/AT:N/PR:L/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N/E:A/MVC:N/MVI:N/MVA:N", 0.0}, // CVE-2026-31431 BTE
	}
	for _, tc := range cases {
		got, ok := cvss4Score(tc.vector)
		if !ok {
			t.Fatalf("cvss4Score(%q): not parsed", tc.vector)
		}
		if got != tc.want {
			t.Errorf("cvss4Score(%q) = %v, want %v", tc.vector, got, tc.want)
		}
	}
}

func TestCVSS4Score_Unparseable(t *testing.T) {
	for _, v := range []string{
		"garbage",
		"CVSS:4.0/AV:N/AC:L",
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
	} {
		if _, ok := cvss4Score(v); ok {
			t.Errorf("cvss4Score(%q): expected ok=false", v)
		}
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
		{"critical CVSS v4", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"}}, "critical"},
		{"high CVSS v4", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:L/UI:N/VC:H/VI:N/VA:N/SC:N/SI:N/SA:N"}}, "high"},
		{"moderate CVSS v4", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:A/VC:N/VI:N/VA:N/SC:L/SI:L/SA:N"}}, "moderate"},
		{"low CVSS v4", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:N/VI:N/VA:N/SC:N/SI:L/SA:N/E:U/CR:L/IR:L/AR:L"}}, "low"},
		{"zero CVSS v4", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:L/AC:L/AT:N/PR:L/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N/E:A/MVC:N/MVI:N/MVA:N"}}, "info"},
		{"malformed CVSS v4 falls back honestly", []Severity{{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L"}}, "moderate"},
		{"unrecognized type falls back honestly", []Severity{{Type: "Ubuntu", Score: "high"}}, "moderate"},
		{
			"v3 wins over v4 whatever the order",
			[]Severity{
				{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:H/SI:H/SA:H"},
				{Type: "CVSS_V3", Score: "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"},
			},
			"moderate",
		},
		{
			"malformed v3 falls through to v4",
			[]Severity{
				{Type: "CVSS_V3", Score: "garbage"},
				{Type: "CVSS_V4", Score: "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:H/SI:H/SA:H"},
			},
			"critical",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SeverityLabel(tc.in); got != tc.want {
				t.Errorf("SeverityLabel() = %q, want %q", got, tc.want)
			}
		})
	}
}
