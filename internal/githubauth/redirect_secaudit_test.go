package githubauth

import "testing"

// A next path is sent back as a Location header, and a browser strips tab,
// CR and LF from a URL before parsing it, so "/\t/host" would read as
// "//host". None of these may be accepted.
func TestIsSafeRedirectPath_RejectsHostSmuggling(t *testing.T) {
	for _, raw := range []string{
		"", "evil.com", "//evil.com", "///evil.com", "/\\evil.com", "/\t/evil.com", "/\n/evil.com",
		"/\r/evil.com", "/\x00/evil.com", "https://evil.com", "http:evil.com", "javascript:alert(1)",
		"/ /evil.com\\", "\\\\evil.com", "/\\/evil.com",
	} {
		if isSafeRedirectPath(raw) {
			t.Errorf("isSafeRedirectPath(%q) = true, want false", raw)
		}
	}
	for _, raw := range []string{"/dashboard/", "/dashboard/terraform-authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A10000&state=x", "/a/b?c=d"} {
		if !isSafeRedirectPath(raw) {
			t.Errorf("isSafeRedirectPath(%q) = false, want true", raw)
		}
	}
}
