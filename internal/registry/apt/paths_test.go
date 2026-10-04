package apt

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	sha256 := strings.Repeat("ab", 32)
	sha512 := strings.Repeat("cd", 64)
	for p, want := range map[string]Kind{
		"dists/bookworm/InRelease":                                   KindMetadata,
		"dists/bookworm/Release":                                     KindMetadata,
		"dists/bookworm/Release.gpg":                                 KindMetadata,
		"dists/bookworm/main/binary-amd64/Packages.xz":               KindMetadata,
		"dists/bookworm/main/binary-amd64/Packages.diff/Index":       KindMetadata,
		"dists/bookworm/main/source/Sources.gz":                      KindMetadata,
		"dists/bookworm/main/Contents-amd64.gz":                      KindMetadata,
		"dists/bookworm/main/i18n/Translation-en.xz":                 KindMetadata,
		"dists/bookworm/main/installer-amd64/current/images/MD5SUMS": KindMetadata,
		"dists/bookworm/main/binary-amd64/by-hash/SHA256/" + sha256:  KindByHash,
		"dists/bookworm/main/binary-amd64/by-hash/MD5Sum/anything":   KindByHash,
		"dists/bookworm/main/binary-amd64/by-hash/SHA256":            KindUnknown,
		"dists/bookworm/by-hash/SHA256/" + sha256 + "/extra":         KindUnknown,
		"dists/bookworm":                               KindUnknown,
		"dists/InRelease":                              KindUnknown,
		"pool/main/b/bash/bash_5.2_amd64.deb":          KindBinary,
		"pool/main/b/bash/bash-udeb_5.2_amd64.udeb":    KindBinary,
		"pool/main/b/bash/bash-dbgsym_5.2_amd64.ddeb":  KindBinary,
		"pool/main/b/bash/bash_5.2.dsc":                KindSource,
		"pool/main/b/bash/bash_5.2.orig.tar.xz":        KindSource,
		"pool/main/b/bash/bash_5.2-1.debian.tar.xz":    KindSource,
		"pool/main/b/bash/bash_5.2-1.diff.gz":          KindSource,
		"pool/main/b/bash/bash_5.2-1_source.buildinfo": KindSource,
		"pool/main/b/bash/README":                      KindUnknown,
		"pool/main/b/bash/Packages":                    KindUnknown,
		"InRelease":                                    KindMetadata,
		"Release.gpg":                                  KindMetadata,
		"Packages.gz":                                  KindMetadata,
		"Sources.xz":                                   KindMetadata,
		"sub/dir/Packages":                             KindMetadata,
		"Packages.diff/Index":                          KindMetadata,
		"Contents-amd64.gz":                            KindMetadata,
		"hello_1.0_amd64.deb":                          KindBinary,
		"nested/hello_1.0_amd64.deb":                   KindBinary,
		"hello_1.0.dsc":                                KindSource,
		"by-hash/SHA512/" + sha512:                     KindByHash,
		"hello.sh":                                     KindUnknown,
		"hello.deb.sig":                                KindUnknown,
		"Packages.exe":                                 KindMetadata, // a name the prefix rule admits; the upstream decides
		"PackagesX":                                    KindUnknown,
		"random/file":                                  KindUnknown,
		"dists/bookworm/main/binary-amd64/Packages.diff/2024-01-01.gz":  KindMetadata,
		"dists/bookworm/main/binary-amd64/Packages.gz/by-hash/SHA256/x": KindByHash,
	} {
		if got := Classify(p); got != want {
			t.Errorf("Classify(%q) = %d, want %d", p, got, want)
		}
	}
}

func TestIsTrustRoot(t *testing.T) {
	for p, want := range map[string]bool{
		"dists/x/InRelease": true, "dists/x/Release": true, "dists/x/Release.gpg": true, "Release": true,
		"dists/x/main/binary-amd64/Packages": false, "dists/x/Release.old": false,
	} {
		if got := IsTrustRoot(p); got != want {
			t.Errorf("IsTrustRoot(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestVerifiableByHash(t *testing.T) {
	sha256 := strings.Repeat("0a", 32)
	sha512 := strings.Repeat("1b", 64)
	cases := []struct {
		path     string
		s256     string
		s512     string
		verified bool
	}{
		{"dists/x/main/binary-amd64/by-hash/SHA256/" + sha256, sha256, "", true},
		{"dists/x/main/binary-amd64/by-hash/SHA512/" + sha512, "", sha512, true},
		{"dists/x/main/binary-amd64/by-hash/SHA1/" + strings.Repeat("a", 40), "", "", false},
		{"dists/x/main/binary-amd64/by-hash/MD5Sum/" + strings.Repeat("a", 32), "", "", false},
		{"dists/x/main/binary-amd64/by-hash/SHA256/" + strings.ToUpper(sha256), "", "", false},
		{"dists/x/main/binary-amd64/by-hash/SHA256/" + sha256[:60], "", "", false},
		{"dists/x/main/binary-amd64/by-hash/SHA512/" + sha256, "", "", false},
		{"dists/x/main/binary-amd64/Packages", "", "", false},
	}
	for _, tc := range cases {
		s256, s512, ok := VerifiableByHash(tc.path)
		if s256 != tc.s256 || s512 != tc.s512 || ok != tc.verified {
			t.Errorf("VerifiableByHash(%q) = %q, %q, %v", tc.path, s256, s512, ok)
		}
	}
}

func TestPackageFilename(t *testing.T) {
	for p, want := range map[string]string{
		"pool/main/b/bash/bash_5.2.15-2+b2_amd64.deb":   "bash 5.2.15-2+b2",
		"pool/main/libs/libstdc++6_14-1_arm64.deb":      "libstdc++6 14-1",
		"x_1.0~rc1_all.udeb":                            "x 1.0~rc1",
		"x_1.0_amd64.ddeb":                              "x 1.0",
		"pool/main/b/bash/bash.deb":                     "",
		"pool/main/b/bash/_1_amd64.deb":                 "",
		"pool/main/b/bash/bash__amd64.deb":              "",
		"pool/main/b/bash/bash_5.2.dsc":                 "",
		"pool/main/b/bash/bash_1.0_amd64.deb/something": "",
	} {
		name, version, ok := PackageFilename(p)
		got := ""
		if ok {
			got = name + " " + version
		}
		if got != want {
			t.Errorf("PackageFilename(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestSourceName(t *testing.T) {
	for p, want := range map[string]string{
		"pool/main/b/bash/bash_5.2.orig.tar.xz": "bash",
		"pool/main/a/acme/acme_1.0.dsc":         "acme",
		"pool/main/a/acme/nounderscore.dsc":     "",
	} {
		if got := SourceName(p); got != want {
			t.Errorf("SourceName(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestValidPath(t *testing.T) {
	for p, want := range map[string]bool{
		"pool/main/libs/libstdc++6/libstdc++6_14-1_amd64.deb": true,
		"pool/main/x/x/x_1:2~3+4_amd64.deb":                   true,
		"":                                                    false, "/abs": false, "a//b": false, "a/./b": false, "a/../b": false,
		"a b": false, "a\\b": false, "a?b": false, "a#b": false, "a%2eb": false, "a\x00b": false, "a\nb": false,
	} {
		if got := ValidPath(p); got != want {
			t.Errorf("ValidPath(%q) = %v, want %v", p, got, want)
		}
	}
}
