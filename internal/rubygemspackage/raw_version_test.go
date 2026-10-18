package rubygemspackage

import "testing"

// The version and platform are stored and rendered into the compact index
// exactly as the gem's metadata spells them, so whitespace the canonical key
// trims away must be refused rather than accepted.
func TestParseVersion_RefusesSurroundingWhitespace(t *testing.T) {
	for _, tc := range []struct{ version, platform string }{
		{"1.0.0", "java\n"},
		{"\n1.0.0", ""},
		{"1.0.0 ", ""},
		{"1.0.0", " x86_64-linux"},
	} {
		if _, err := ParseVersion(tc.version, tc.platform); err == nil {
			t.Errorf("ParseVersion(%q, %q) accepted a value with surrounding whitespace", tc.version, tc.platform)
		}
	}
}
