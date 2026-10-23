package tombstones

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

type versionCase struct {
	eco      ecosystem.Ecosystem
	in, want string
}

func TestCanonicalVersionEqual(t *testing.T) {
	// Each group lists spellings of one release; all must share a key.
	groups := []struct {
		eco  ecosystem.Ecosystem
		same []string
	}{
		{ecosystem.PyPI, []string{"1.0", "1.0.0", "1.0.0.0", "v1.0", "01.00", "0!1.0", " 1.0 "}},
		{ecosystem.PyPI, []string{"1.0.post0", "1.0-0", "1.0.POST", "1.0-post0", "1.0_rev0", "1.0r0"}},
		{ecosystem.PyPI, []string{"1.0a1", "1.0.alpha1", "1.0-A.1", "1.0_a_1", "1.0a01"}},
		{ecosystem.PyPI, []string{"1.0rc1", "1.0c1", "1.0pre1", "1.0.preview.1", "1.0RC1"}},
		{ecosystem.PyPI, []string{"1.0.dev", "1.0.dev0", "1.0-dev0", "1.0DEV"}},
		{ecosystem.PyPI, []string{"1.0+Ubuntu-1", "1.0+ubuntu.1", "1.0+ubuntu_01"}},
		{ecosystem.PyPI, []string{"1!2.0", "01!2", "1!2.0.0"}},
		{ecosystem.NPM, []string{"1.2.3", "v1.2.3", "=1.2.3", "1.2.3+build.5", "1.2.3+other"}},
		{ecosystem.Cargo, []string{"1.2.3-beta.1", "1.2.3-beta.1+x", "1.2.3-beta.1+y"}},
		{ecosystem.Terraform, []string{"1.2.3", "1.2.3+build"}},
		{ecosystem.Helm, []string{"0.1.0", "0.1.0+3"}},
		{ecosystem.Go, []string{"v1.2.3", "v1.2.3+meta", "v1.2.3"}},
		{ecosystem.Go, []string{"v2.0.0+incompatible"}},
		{ecosystem.NuGet, []string{"1.0", "1.0.0", "1.0.0.0", "01.00.000", "1.0.0+meta"}},
		{ecosystem.NuGet, []string{"1.0.0-Beta", "1.0-beta", "1.0.0-BETA+x"}},
		{ecosystem.NuGet, []string{"1.0.0.1", "1.0.0.01", "01.0.0.1"}},
		{ecosystem.RubyGems, []string{"1.0", "1.0.0", "1", "01.0.0.0"}},
		{ecosystem.RubyGems, []string{"1.0.0.pre", "1.0.pre", "1.0.0.PRE", "1.0pre"}},
		{ecosystem.RubyGems, []string{"1.0-1", "1.0.pre.1", "1.pre.1"}},
		{ecosystem.RubyGems, []string{"1.0", "1.0/ruby"}},
		{ecosystem.Composer, []string{"1.0.0", "v1.0", "1", "1.0.0.0", "1.0.0+build", "1.0.0-stable", "1.0.0@stable"}},
		{ecosystem.Composer, []string{"1.0.0-beta1", "1.0.0b1", "1.0-BETA.1", "1.0.0beta1"}},
		{ecosystem.Composer, []string{"1.0.0-rc2", "1.0.0RC2", "v1.0.0-RC.2"}},
		{ecosystem.Maven, []string{"1.0.0", "1.0.0"}},
		{ecosystem.Apt, []string{"1.0-1/amd64", "0:1.0-1/amd64", "1.00-001/AMD64", "00:01.0-1/amd64"}},
		{ecosystem.Apt, []string{"1.0/amd64", "1.0-0/amd64", "0:1.0-0/amd64"}},
		{ecosystem.RPM, []string{"1.2.3-4.el9/x86_64", "0:1.2.3-4.el9/x86_64", "1.02.3-04.el9/X86_64", "1_2_3-4.el9/x86_64"}},
		{ecosystem.Apk, []string{"1.2.3-r0", "1.2.3", "01.2.3-r0"}},
		{ecosystem.Docker, []string{"sha256:" + hex64("a")}},
	}
	for _, g := range groups {
		want, err := CanonicalVersion(g.eco, g.same[0])
		if err != nil {
			t.Fatalf("%s %q: %v", g.eco, g.same[0], err)
		}
		for _, s := range g.same[1:] {
			got, err := CanonicalVersion(g.eco, s)
			if err != nil || got != want {
				t.Errorf("%s %q = %q, %v; want %q (as %q)", g.eco, s, got, err, want, g.same[0])
			}
		}
	}
}

func hex64(c string) string {
	s := ""
	for range 64 {
		s += c
	}
	return s
}

func TestCanonicalVersionKeys(t *testing.T) {
	for _, c := range []versionCase{
		{ecosystem.PyPI, "1.0", "1"},
		{ecosystem.PyPI, "1.2.0", "1.2"},
		{ecosystem.PyPI, "1.0.0", "1"},
		{ecosystem.PyPI, "2!1.0.post1.dev2", "2!1.post1.dev2"},
		{ecosystem.PyPI, "1.0-1", "1.post1"},
		{ecosystem.PyPI, "1.0.0rc1+Local.01", "1rc1+local.1"},
		{ecosystem.NPM, "1.2.3-Beta.1+x", "1.2.3-Beta.1"},
		{ecosystem.Go, "v1.2", "v1.2.0"},
		{ecosystem.Go, "v2.0.0+incompatible", "v2.0.0+incompatible"},
		{ecosystem.Go, "v1.2.3+meta", "v1.2.3"},
		{ecosystem.Go, "v0.0.0-20190101000000-abcdefabcdef", "v0.0.0-20190101000000-abcdefabcdef"},
		{ecosystem.Go, "v1.2.4-0.20190101000000-abcdefabcdef", "v1.2.4-0.20190101000000-abcdefabcdef"},
		{ecosystem.NuGet, "1.2", "1.2.0"},
		{ecosystem.NuGet, "1.2.3.4", "1.2.3.4"},
		{ecosystem.NuGet, "1.0.0-Beta.01", "1.0.0-beta.1"},
		{ecosystem.RubyGems, "1.0", "1/ruby"},
		{ecosystem.RubyGems, "1.2.0", "1.2/ruby"},
		{ecosystem.RubyGems, "1.0.0.pre1", "1.pre.1/ruby"},
		{ecosystem.RubyGems, "2.0.0/java", "2/java"},
		{ecosystem.RubyGems, "2.0.0/x86_64-linux", "2/x86_64-linux"},
		{ecosystem.Composer, "1.0.0", "1.0.0.0"},
		{ecosystem.Composer, "v2.3.4.5", "2.3.4.5"},
		{ecosystem.Composer, "1.0-beta2", "1.0.0.0-beta2"},
		{ecosystem.Composer, "1.0.0-patch1", "1.0.0.0-patch1"},
		{ecosystem.Composer, "1.0.0pl2", "1.0.0.0-patch2"},
		{ecosystem.Composer, "2024.01.15", "2024.01.15.0"},
		{ecosystem.Composer, "20240115", "20240115"},
		{ecosystem.Apt, "1:2.3-1ubuntu1/amd64", "1:2.3-1ubuntu1/amd64"},
		{ecosystem.Apt, "1.0~rc1-1/arm64", "0:1.0~rc1-1/arm64"},
		{ecosystem.RPM, "1:2.3-4.el9/noarch", "1:2.3-4.el.9/noarch"},
		{ecosystem.RPM, "1.0~rc1-1/x86_64", "0:1.0.~.rc.1-1/x86_64"},
	} {
		got, err := CanonicalVersion(c.eco, c.in)
		if err != nil || got != c.want {
			t.Errorf("%s %q = %q, %v; want %q", c.eco, c.in, got, err, c.want)
		}
	}
}

func TestCanonicalVersionDistinct(t *testing.T) {
	// Spellings that look alike but are different releases must not share a key.
	for _, c := range []struct {
		eco  ecosystem.Ecosystem
		a, b string
	}{
		{ecosystem.PyPI, "1.0", "1.0.post0"},
		{ecosystem.PyPI, "1.0", "1.0.0.1"},
		{ecosystem.PyPI, "1.0", "1.0+local"},
		{ecosystem.PyPI, "1.0", "1!1.0"},
		{ecosystem.PyPI, "1.0a1", "1.0b1"},
		{ecosystem.NPM, "1.0.0", "1.0.0-0"},
		{ecosystem.NPM, "1.2.3-beta", "1.2.3-Beta"},
		{ecosystem.Go, "v2.0.0", "v2.0.0+incompatible"},
		{ecosystem.Go, "v1.2.3", "v1.2.4"},
		{ecosystem.NuGet, "1.0.0", "1.0.0.1"},
		{ecosystem.NuGet, "1.0.0", "1.0.0-rc"},
		{ecosystem.RubyGems, "1.0", "1.0/java"},
		{ecosystem.RubyGems, "1.0", "1.0.1"},
		{ecosystem.RubyGems, "1.0", "1.0.pre"},
		{ecosystem.Composer, "1.0.0", "1.0.0-beta1"},
		{ecosystem.Maven, "1.0", "1.0.0"},
		{ecosystem.Apt, "1.0/amd64", "1.0/arm64"},
		{ecosystem.Apt, "1.0/amd64", "1:1.0/amd64"},
		{ecosystem.Apt, "1.0/amd64", "1.0.0/amd64"},
		{ecosystem.Apt, "1.0-1/amd64", "1.0-2/amd64"},
		{ecosystem.RPM, "1.0-1/x86_64", "1.0-1/aarch64"},
		{ecosystem.RPM, "1.0-1/x86_64", "1:1.0-1/x86_64"},
		{ecosystem.RPM, "1.0~rc1-1/x86_64", "1.0-1/x86_64"},
		{ecosystem.RPM, "1.0^1-1/x86_64", "1.0-1/x86_64"},
		{ecosystem.Docker, "sha256:" + hex64("a"), "sha256:" + hex64("b")},
	} {
		a, err := CanonicalVersion(c.eco, c.a)
		if err != nil {
			t.Fatalf("%s %q: %v", c.eco, c.a, err)
		}
		b, err := CanonicalVersion(c.eco, c.b)
		if err != nil {
			t.Fatalf("%s %q: %v", c.eco, c.b, err)
		}
		if a == b {
			t.Errorf("%s %q and %q share the key %q", c.eco, c.a, c.b, a)
		}
	}
}

func TestCanonicalVersionNotTombstonable(t *testing.T) {
	for _, c := range []struct {
		eco ecosystem.Ecosystem
		v   string
	}{
		{ecosystem.Maven, "1.0-SNAPSHOT"},
		{ecosystem.Maven, "1.0-snapshot"},
		{ecosystem.Maven, "SNAPSHOT"},
		{ecosystem.Maven, "1.0-20240115.123456-7"},
		{ecosystem.Composer, "dev-main"},
		{ecosystem.Composer, "dev-feature/x"},
		{ecosystem.Composer, "master"},
		{ecosystem.Composer, "1.0.x-dev"},
		{ecosystem.Composer, "2.0.0-dev"},
	} {
		_, err := CanonicalVersion(c.eco, c.v)
		if !errors.Is(err, ErrNotTombstonable) {
			t.Errorf("%s %q: err = %v, want ErrNotTombstonable", c.eco, c.v, err)
		}
		if errors.Is(err, ErrInvalidVersion) {
			t.Errorf("%s %q: not tombstonable must differ from invalid", c.eco, c.v)
		}
	}
}

func TestCanonicalVersionInvalid(t *testing.T) {
	long := make([]byte, maxVersionLen+1)
	for i := range long {
		long[i] = '1'
	}
	for _, c := range []struct {
		eco ecosystem.Ecosystem
		v   string
	}{
		{ecosystem.PyPI, ""},
		{ecosystem.PyPI, "abc"},
		{ecosystem.PyPI, "1.0.foo"},
		{ecosystem.PyPI, "1..0"},
		{ecosystem.PyPI, string(long)},
		{ecosystem.NPM, "1.2"},
		{ecosystem.NPM, "01.2.3"},
		{ecosystem.NPM, "latest"},
		{ecosystem.Cargo, "1.2"},
		{ecosystem.Terraform, "v1.2.3"},
		{ecosystem.Helm, "1"},
		{ecosystem.Go, "1.2.3"},
		{ecosystem.Go, "master"},
		{ecosystem.NuGet, "1.2.3.4.5"},
		{ecosystem.NuGet, "latest"},
		{ecosystem.RubyGems, "latest"},
		{ecosystem.RubyGems, "1.0/"},
		{ecosystem.RubyGems, "1.0/bad platform"},
		{ecosystem.Composer, "not a version"},
		{ecosystem.Maven, "1.0/../x"},
		{ecosystem.Apt, "1.0-1"},
		{ecosystem.Apt, "1.0-1/"},
		{ecosystem.Apt, "x1.0-1/amd64"},
		{ecosystem.Apt, "a:1.0-1/amd64"},
		{ecosystem.Apt, "1.0-/amd64"},
		{ecosystem.RPM, "1.0/x86_64"},
		{ecosystem.RPM, "1.0-1"},
		{ecosystem.RPM, "1.0-1-2/x86_64"},
		{ecosystem.RPM, "x:1.0-1/x86_64"},
		{ecosystem.Apk, "not a version"},
		{ecosystem.Apk, "1.2.3-r"},
		{ecosystem.Docker, "latest"},
		{ecosystem.Docker, "v1.2.3"},
		{ecosystem.Docker, "sha256:abc"},
		{ecosystem.Docker, "sha256:" + hex64("A")},
		{ecosystem.Docker, "sha512:" + hex64("a")},
		{"unknown", "1.0"},
	} {
		_, err := CanonicalVersion(c.eco, c.v)
		if !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("%s %q: err = %v, want ErrInvalidVersion", c.eco, c.v, err)
		}
	}
}

func TestCanonicalName(t *testing.T) {
	for _, c := range []struct {
		eco      ecosystem.Ecosystem
		in, want string
	}{
		{ecosystem.PyPI, "Foo_Bar.baz", "foo-bar-baz"},
		{ecosystem.PyPI, "foo--bar", "foo-bar"},
		{ecosystem.Cargo, "Serde_Json", "serde-json"},
		{ecosystem.NPM, "@Acme/Pkg", "@acme/pkg"},
		{ecosystem.NuGet, "Newtonsoft.Json", "newtonsoft.json"},
		{ecosystem.RubyGems, "Rails", "rails"},
		{ecosystem.Maven, "Org.Acme:Lib", "org.acme:lib"},
		{ecosystem.Composer, "Acme/Lib", "acme/lib"},
		{ecosystem.Helm, "Nginx", "nginx"},
		{ecosystem.Helm, "/nginx/", "nginx"},
		{ecosystem.Docker, "Team/App", "team/app"},
		{ecosystem.Apt, "Libfoo", "libfoo"},
		{ecosystem.RPM, "Foo", "Foo"},
	} {
		got, err := CanonicalName(c.eco, c.in)
		if err != nil || got != c.want {
			t.Errorf("%s %q = %q, %v; want %q", c.eco, c.in, got, err, c.want)
		}
	}
	for _, c := range []struct {
		eco ecosystem.Ecosystem
		in  string
	}{
		{ecosystem.Maven, "lib"},
		{ecosystem.PyPI, " "},
		{"unknown", "x"},
	} {
		if _, err := CanonicalName(c.eco, c.in); err == nil {
			t.Errorf("%s %q: want an error", c.eco, c.in)
		}
	}
}

func TestCanonicalVersionCoversEveryEcosystem(t *testing.T) {
	for _, eco := range ecosystem.All {
		_, err := CanonicalVersion(eco, "x")
		if err != nil && !errors.Is(err, ErrInvalidVersion) && !errors.Is(err, ErrNotTombstonable) {
			t.Errorf("%s: unexpected error %v", eco, err)
		}
		if err != nil && err.Error() == "tombstones: invalid version: unknown ecosystem \""+string(eco)+"\"" {
			t.Errorf("%s has no canonical version rule", eco)
		}
	}
}
