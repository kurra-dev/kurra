package tombstones

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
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
		{registries.PyPI, []string{"1.0", "1.0.0", "1.0.0.0", "v1.0", "01.00", "0!1.0", " 1.0 "}},
		{registries.PyPI, []string{"1.0.post0", "1.0-0", "1.0.POST", "1.0-post0", "1.0_rev0", "1.0r0"}},
		{registries.PyPI, []string{"1.0a1", "1.0.alpha1", "1.0-A.1", "1.0_a_1", "1.0a01"}},
		{registries.PyPI, []string{"1.0rc1", "1.0c1", "1.0pre1", "1.0.preview.1", "1.0RC1"}},
		{registries.PyPI, []string{"1.0.dev", "1.0.dev0", "1.0-dev0", "1.0DEV"}},
		{registries.PyPI, []string{"1.0+Ubuntu-1", "1.0+ubuntu.1", "1.0+ubuntu_01"}},
		{registries.PyPI, []string{"1!2.0", "01!2", "1!2.0.0"}},
		{registries.NPM, []string{"1.2.3", "v1.2.3", "=1.2.3", "1.2.3+build.5", "1.2.3+other"}},
		{registries.Cargo, []string{"1.2.3-beta.1", "1.2.3-beta.1+x", "1.2.3-beta.1+y"}},
		{registries.Terraform, []string{"1.2.3", "1.2.3+build"}},
		{registries.Helm, []string{"0.1.0", "0.1.0+3"}},
		{registries.Go, []string{"v1.2.3", "v1.2.3+meta", "v1.2.3"}},
		{registries.Go, []string{"v2.0.0+incompatible"}},
		{registries.NuGet, []string{"1.0", "1.0.0", "1.0.0.0", "01.00.000", "1.0.0+meta"}},
		{registries.NuGet, []string{"1.0.0-Beta", "1.0-beta", "1.0.0-BETA+x"}},
		{registries.NuGet, []string{"1.0.0.1", "1.0.0.01", "01.0.0.1"}},
		{registries.RubyGems, []string{"1.0", "1.0.0", "1", "01.0.0.0"}},
		{registries.RubyGems, []string{"1.0.0.pre", "1.0.pre", "1.0.0.PRE", "1.0pre"}},
		{registries.RubyGems, []string{"1.0-1", "1.0.pre.1", "1.pre.1"}},
		{registries.RubyGems, []string{"1.0", "1.0/ruby"}},
		{registries.Composer, []string{"1.0.0", "v1.0", "1", "1.0.0.0", "1.0.0+build", "1.0.0-stable", "1.0.0@stable"}},
		{registries.Composer, []string{"1.0.0-beta1", "1.0.0b1", "1.0-BETA.1", "1.0.0beta1"}},
		{registries.Composer, []string{"1.0.0-rc2", "1.0.0RC2", "v1.0.0-RC.2"}},
		{registries.Maven, []string{"1.0.0", "1.0.0"}},
		{registries.Apt, []string{"1.0-1/amd64", "0:1.0-1/amd64", "1.00-001/AMD64", "00:01.0-1/amd64"}},
		{registries.Apt, []string{"1.0/amd64", "1.0-0/amd64", "0:1.0-0/amd64"}},
		{registries.RPM, []string{"1.2.3-4.el9/x86_64", "0:1.2.3-4.el9/x86_64", "1.02.3-04.el9/X86_64", "1_2_3-4.el9/x86_64"}},
		{registries.Apk, []string{"1.2.3-r0", "1.2.3", "01.2.3-r0"}},
		{registries.Docker, []string{"sha256:" + hex64("a")}},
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
		{registries.PyPI, "1.0", "1"},
		{registries.PyPI, "1.2.0", "1.2"},
		{registries.PyPI, "1.0.0", "1"},
		{registries.PyPI, "2!1.0.post1.dev2", "2!1.post1.dev2"},
		{registries.PyPI, "1.0-1", "1.post1"},
		{registries.PyPI, "1.0.0rc1+Local.01", "1rc1+local.1"},
		{registries.NPM, "1.2.3-Beta.1+x", "1.2.3-Beta.1"},
		{registries.Go, "v1.2", "v1.2.0"},
		{registries.Go, "v2.0.0+incompatible", "v2.0.0+incompatible"},
		{registries.Go, "v1.2.3+meta", "v1.2.3"},
		{registries.Go, "v0.0.0-20190101000000-abcdefabcdef", "v0.0.0-20190101000000-abcdefabcdef"},
		{registries.Go, "v1.2.4-0.20190101000000-abcdefabcdef", "v1.2.4-0.20190101000000-abcdefabcdef"},
		{registries.NuGet, "1.2", "1.2.0"},
		{registries.NuGet, "1.2.3.4", "1.2.3.4"},
		{registries.NuGet, "1.0.0-Beta.01", "1.0.0-beta.1"},
		{registries.RubyGems, "1.0", "1/ruby"},
		{registries.RubyGems, "1.2.0", "1.2/ruby"},
		{registries.RubyGems, "1.0.0.pre1", "1.pre.1/ruby"},
		{registries.RubyGems, "2.0.0/java", "2/java"},
		{registries.RubyGems, "2.0.0/x86_64-linux", "2/x86_64-linux"},
		{registries.Composer, "1.0.0", "1.0.0.0"},
		{registries.Composer, "v2.3.4.5", "2.3.4.5"},
		{registries.Composer, "1.0-beta2", "1.0.0.0-beta2"},
		{registries.Composer, "1.0.0-patch1", "1.0.0.0-patch1"},
		{registries.Composer, "1.0.0pl2", "1.0.0.0-patch2"},
		{registries.Composer, "2024.01.15", "2024.01.15.0"},
		{registries.Composer, "20240115", "20240115"},
		{registries.Apt, "1:2.3-1ubuntu1/amd64", "1:2.3-1ubuntu1/amd64"},
		{registries.Apt, "1.0~rc1-1/arm64", "0:1.0~rc1-1/arm64"},
		{registries.RPM, "1:2.3-4.el9/noarch", "1:2.3-4.el.9/noarch"},
		{registries.RPM, "1.0~rc1-1/x86_64", "0:1.0.~.rc.1-1/x86_64"},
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
		{registries.PyPI, "1.0", "1.0.post0"},
		{registries.PyPI, "1.0", "1.0.0.1"},
		{registries.PyPI, "1.0", "1.0+local"},
		{registries.PyPI, "1.0", "1!1.0"},
		{registries.PyPI, "1.0a1", "1.0b1"},
		{registries.NPM, "1.0.0", "1.0.0-0"},
		{registries.NPM, "1.2.3-beta", "1.2.3-Beta"},
		{registries.Go, "v2.0.0", "v2.0.0+incompatible"},
		{registries.Go, "v1.2.3", "v1.2.4"},
		{registries.NuGet, "1.0.0", "1.0.0.1"},
		{registries.NuGet, "1.0.0", "1.0.0-rc"},
		{registries.RubyGems, "1.0", "1.0/java"},
		{registries.RubyGems, "1.0", "1.0.1"},
		{registries.RubyGems, "1.0", "1.0.pre"},
		{registries.Composer, "1.0.0", "1.0.0-beta1"},
		{registries.Maven, "1.0", "1.0.0"},
		{registries.Apt, "1.0/amd64", "1.0/arm64"},
		{registries.Apt, "1.0/amd64", "1:1.0/amd64"},
		{registries.Apt, "1.0/amd64", "1.0.0/amd64"},
		{registries.Apt, "1.0-1/amd64", "1.0-2/amd64"},
		{registries.RPM, "1.0-1/x86_64", "1.0-1/aarch64"},
		{registries.RPM, "1.0-1/x86_64", "1:1.0-1/x86_64"},
		{registries.RPM, "1.0~rc1-1/x86_64", "1.0-1/x86_64"},
		{registries.RPM, "1.0^1-1/x86_64", "1.0-1/x86_64"},
		{registries.Docker, "sha256:" + hex64("a"), "sha256:" + hex64("b")},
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
		{registries.Maven, "1.0-SNAPSHOT"},
		{registries.Maven, "1.0-snapshot"},
		{registries.Maven, "SNAPSHOT"},
		{registries.Maven, "1.0-20240115.123456-7"},
		{registries.Composer, "dev-main"},
		{registries.Composer, "dev-feature/x"},
		{registries.Composer, "master"},
		{registries.Composer, "1.0.x-dev"},
		{registries.Composer, "2.0.0-dev"},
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
		{registries.PyPI, ""},
		{registries.PyPI, "abc"},
		{registries.PyPI, "1.0.foo"},
		{registries.PyPI, "1..0"},
		{registries.PyPI, string(long)},
		{registries.NPM, "1.2"},
		{registries.NPM, "01.2.3"},
		{registries.NPM, "latest"},
		{registries.Cargo, "1.2"},
		{registries.Terraform, "v1.2.3"},
		{registries.Helm, "1"},
		{registries.Go, "1.2.3"},
		{registries.Go, "master"},
		{registries.NuGet, "1.2.3.4.5"},
		{registries.NuGet, "latest"},
		{registries.RubyGems, "latest"},
		{registries.RubyGems, "1.0/"},
		{registries.RubyGems, "1.0/bad platform"},
		{registries.Composer, "not a version"},
		{registries.Maven, "1.0/../x"},
		{registries.Apt, "1.0-1"},
		{registries.Apt, "1.0-1/"},
		{registries.Apt, "x1.0-1/amd64"},
		{registries.Apt, "a:1.0-1/amd64"},
		{registries.Apt, "1.0-/amd64"},
		{registries.RPM, "1.0/x86_64"},
		{registries.RPM, "1.0-1"},
		{registries.RPM, "1.0-1-2/x86_64"},
		{registries.RPM, "x:1.0-1/x86_64"},
		{registries.Apk, "not a version"},
		{registries.Apk, "1.2.3-r"},
		{registries.Docker, "latest"},
		{registries.Docker, "v1.2.3"},
		{registries.Docker, "sha256:abc"},
		{registries.Docker, "sha256:" + hex64("A")},
		{registries.Docker, "sha512:" + hex64("a")},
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
		{registries.PyPI, "Foo_Bar.baz", "foo-bar-baz"},
		{registries.PyPI, "foo--bar", "foo-bar"},
		{registries.Cargo, "Serde_Json", "serde-json"},
		{registries.NPM, "@Acme/Pkg", "@acme/pkg"},
		{registries.NuGet, "Newtonsoft.Json", "newtonsoft.json"},
		{registries.RubyGems, "Rails", "rails"},
		{registries.Maven, "Org.Acme:Lib", "org.acme:lib"},
		{registries.Composer, "Acme/Lib", "acme/lib"},
		{registries.Helm, "Nginx", "nginx"},
		{registries.Helm, "/nginx/", "nginx"},
		{registries.Docker, "Team/App", "team/app"},
		{registries.Apt, "Libfoo", "libfoo"},
		{registries.RPM, "Foo", "Foo"},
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
		{registries.Maven, "lib"},
		{registries.PyPI, " "},
		{"unknown", "x"},
	} {
		if _, err := CanonicalName(c.eco, c.in); err == nil {
			t.Errorf("%s %q: want an error", c.eco, c.in)
		}
	}
}

func TestCanonicalVersionCoversEveryEcosystem(t *testing.T) {
	for _, eco := range registries.Ecosystems {
		_, err := CanonicalVersion(ecosystem.Ecosystem(eco), "x")
		if err != nil && !errors.Is(err, ErrInvalidVersion) && !errors.Is(err, ErrNotTombstonable) {
			t.Errorf("%s: unexpected error %v", eco, err)
		}
		if err != nil && err.Error() == "tombstones: invalid version: unknown ecosystem \""+eco+"\"" {
			t.Errorf("%s has no canonical version rule", eco)
		}
	}
}
