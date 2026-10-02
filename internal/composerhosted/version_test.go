package composerhosted

import "testing"

func TestNormalizeVersion(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"1.0.0", "1.0.0.0", true},
		{"v2.3", "2.3.0.0", true},
		{"1.2.3.4", "1.2.3.4", true},
		{"1.0.0-beta2", "1.0.0.0-beta2", true},
		{"1.0.0-b2", "1.0.0.0-beta2", true},
		{"1.0.0-RC1", "1.0.0.0-RC1", true},
		{"1.0.0-stable", "1.0.0.0", true},
		{"1.0.0-p1", "1.0.0.0-patch1", true},
		{"dev-main", "dev-main", true},
		{"2.x-dev", "2.9999999.9999999.9999999-dev", true},
		{"not a version", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeVersion(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("normalizeVersion(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
