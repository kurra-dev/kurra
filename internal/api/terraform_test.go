package api

import "testing"

func TestTerraformIsCacheableModuleSource(t *testing.T) {
	cases := []struct {
		source string
		want   bool
	}{
		{"https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip", true},
		{"http://example.com/module.zip", true},
		{"git::https://github.com/terraform-aws-modules/terraform-aws-vpc?ref=v5.19.0", false},
		{"github.com/hashicorp/example", false}, // no scheme -> not a plain http(s) URL
		{"https://example.com/archive.zip//subdir", false},
		{"https://user:pass@example.com/archive.zip", false},
		{"", false},
	}
	for _, c := range cases {
		if got := terraformIsCacheableModuleSource(c.source); got != c.want {
			t.Errorf("terraformIsCacheableModuleSource(%q) = %v, want %v", c.source, got, c.want)
		}
	}
}

func TestTerraformModuleArchiveType(t *testing.T) {
	cases := []struct{ source, want string }{
		{"https://example.test/m.zip", "zip"},
		{"https://example.test/m.tar.gz", "tar.gz"},
		{"https://example.test/m.tgz", "tgz"},
		{"https://example.test/M.TAR.GZ", "tar.gz"},
		{"https://gitlab.example/api/pkg?archive=tgz", "tgz"},
		{"https://example.test/m.zip?archive=tar.gz", "tar.gz"},
		{"https://api.example/tarball/v1", ""},
		{"https://example.test/m.zip?archive=false", "zip"},
	}
	for _, c := range cases {
		if got := terraformModuleArchiveType(c.source); got != c.want {
			t.Errorf("terraformModuleArchiveType(%q) = %q, want %q", c.source, got, c.want)
		}
	}
}

func TestTerraformStripGetterParams(t *testing.T) {
	fetch, checksum := terraformStripGetterParams("https://cdn.example.com/f?token=abc&archive=tgz&checksum=sha256:0123")
	if fetch != "https://cdn.example.com/f?token=abc" || checksum != "sha256:0123" {
		t.Fatalf("got %q, %q", fetch, checksum)
	}
	fetch, checksum = terraformStripGetterParams("https://cdn.example.com/f.zip")
	if fetch != "https://cdn.example.com/f.zip" || checksum != "" {
		t.Fatalf("got %q, %q", fetch, checksum)
	}
}

func TestTerraformAbsoluteURL(t *testing.T) {
	const base = "https://registry.example.com/v1/providers/a/b/1.0.0/download/linux/amd64"
	for ref, want := range map[string]string{
		"https://releases.example.com/z.zip": "https://releases.example.com/z.zip",
		"/files/z.zip":                       "https://registry.example.com/files/z.zip",
		"../z.zip":                           "https://registry.example.com/v1/providers/a/b/1.0.0/download/z.zip",
	} {
		if got, err := terraformAbsoluteURL(base, ref); err != nil || got != want {
			t.Errorf("terraformAbsoluteURL(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	for _, ref := range []string{"file:///etc/passwd", "git::https://x/y", "https://user:pw@example.com/z", "gopher://x/y"} {
		if got, err := terraformAbsoluteURL(base, ref); err == nil {
			t.Errorf("terraformAbsoluteURL(%q) = %q, want an error", ref, got)
		}
	}
}
