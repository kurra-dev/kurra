package fileversion_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/fileversion"
)

type row struct {
	name, path string
	want       string // "" means the file has no version to recover
}

func run(t *testing.T, ecosystem string, rows []row) {
	t.Helper()
	for _, r := range rows {
		got, ok := fileversion.Of(ecosystem, r.name, r.path)
		if r.want == "" {
			if ok || got != "" {
				t.Errorf("%s %q %q = (%q, %v), want no version", ecosystem, r.name, r.path, got, ok)
			}
			continue
		}
		if !ok || got != r.want {
			t.Errorf("%s %q %q = (%q, %v), want %q", ecosystem, r.name, r.path, got, ok, r.want)
		}
	}
}

func TestNPM(t *testing.T) {
	run(t, "npm", []row{
		{"left-pad", "left-pad-1.3.0.tgz", "1.3.0"},
		{"left-pad", "left-pad/-/left-pad-1.3.0.tgz", "1.3.0"},
		{"@babel/core", "core-7.24.0.tgz", "7.24.0"},
		{"@babel/core", "@babel/core/-/core-7.24.0.tgz", "7.24.0"},
		{"core", "core-7.24.0-beta.1+build.5.tgz", "7.24.0-beta.1+build.5"},
		{"a-b", "a-b-2.0.0.tgz", "2.0.0"},
		// Not a tarball of this package.
		{"left-pad", "right-pad-1.3.0.tgz", ""},
		{"left-pad", "left-pad-1.3.0.zip", ""},
		{"left-pad", "left-pad-.tgz", ""},
		{"left-pad", "left-pad.tgz", ""},
		{"left-pad", "", ""},
		{"", "left-pad-1.3.0.tgz", ""},
		{"@scope/", "-1.0.0.tgz", ""},
	})
}

func TestPyPI(t *testing.T) {
	run(t, "pypi", []row{
		// Wheels and the three sdist archives.
		{"requests", "requests-2.31.0-py3-none-any.whl", "2.31.0"},
		{"numpy", "numpy-1.26.4-cp312-cp312-manylinux_2_17_x86_64.manylinux2014_x86_64.whl", "1.26.4"},
		{"requests", "requests-2.31.0.tar.gz", "2.31.0"},
		{"requests", "requests-2.31.0.tar.bz2", "2.31.0"},
		{"requests", "requests-2.31.0.zip", "2.31.0"},
		{"requests", "requests-2.31.0.tar.xz", "2.31.0"},
		{"requests", "requests-2.31.0.tgz", "2.31.0"},
		{"requests", "requests-2.31.0.egg", "2.31.0"},
		{"requests", "requests-2.31.0.tar.xz.metadata", "2.31.0"},
		{"requests", "requests-2.31.0.egg.asc", "2.31.0"},
		{"foo", "foo-1.0rc1.dev3+local.tar.gz", "1.0rc1.dev3+local"},
		{"Django", "Django-4.2.1-py3-none-any.whl", "4.2.1"},
		{"name", "name-1.0-1-py3-none-any.whl", "1.0"}, // a wheel's build tag
		{"scikit-learn", "scikit-learn-1.3.0-cp311-cp311-manylinux.whl", "1.3.0"},
		{"zope-interface", "zope-interface-6.4.zip", "6.4"},
		{"numpy", "numpy-2.0.0-1-cp312-cp312-win_amd64.whl", "2.0.0"},
		// The file as the mirror addresses it, and the index's own URL.
		{"requests", "https/files.pythonhosted.org/packages/aa/bb/requests-2.31.0-py3-none-any.whl", "2.31.0"},
		// A name that is not normalized, or spelled as the file is.
		{"Foo_Bar", "foo-bar-1.0.tar.gz", "1.0"},
		{"foo.bar", "foo_bar-1.0-py3-none-any.whl", "1.0"},
		{"foo--bar", "foo.bar-1.0.zip", "1.0"},
		{"zope.interface", "zope.interface-6.1.tar.gz", "6.1"},
		// A name that is a prefix of a longer project's: the file reads as
		// project "a" at version "1" (the caller that cares checks every
		// project the file name could mean).
		{"a", "a-1-1.0.tar.gz", "1"},
		{"a-1", "a-1-1.0.tar.gz", "1.0"},
		// The files that describe a distribution belong to its version.
		{"requests", "requests-2.31.0-py3-none-any.whl.metadata", "2.31.0"},
		{"requests", "requests-2.31.0.tar.gz.metadata", "2.31.0"},
		{"requests", "requests-2.31.0.tar.gz.asc", "2.31.0"},
		{"requests", "https/files.pythonhosted.org/packages/aa/requests-2.31.0-py3-none-any.whl.metadata", "2.31.0"},
		// Not a distribution of this project.
		{"requests", "urllib3-2.0.0.tar.gz", ""},
		{"somepkg", "somepkg-1.0.0.exe", ""},
		{"somepkg", "somepkg-1.0.0.msi", ""},
		{"somepkg", "somepkg-1.0.0.rpm", ""},
		{"requests", "requests-2.31.0", ""},
		{"requests", "requests-.tar.gz", ""},
		{"requests", "requests.tar.gz", ""},
		{"requests", ".metadata", ""},
		{"requests", "", ""},
		{"", "requests-2.31.0.tar.gz", ""},
	})
}

func TestRubyGems(t *testing.T) {
	run(t, "rubygems", []row{
		{"rails", "rails-7.1.0.gem", "7.1.0"},
		{"rails-html-sanitizer", "rails-html-sanitizer-1.6.0.gem", "1.6.0"},
		{"rails", "rails-7.1.0.rc1.gem", "7.1.0.rc1"},
		// A platform gem's version stops at the first hyphen.
		{"nokogiri", "nokogiri-1.16.0-x86_64-linux.gem", "1.16.0"},
		{"nokogiri", "nokogiri-1.16.0-java.gem", "1.16.0"},
		{"nokogiri", "nokogiri-1.16.0.gem", "1.16.0"},
		// Not a gem of this name.
		{"rails", "railties-7.1.0.gem", ""},
		{"rails", "rails-7.1.0.tgz", ""},
		{"rails", "rails-.gem", ""},
		{"rails", "rails-7.1.0", ""},
		{"rails", "", ""},
		{"", "rails-7.1.0.gem", ""},
	})
}

// RubyGemsRelease keeps the platform: it is the key a gem's publish time is
// stored under.
func TestRubyGemsRelease(t *testing.T) {
	for _, r := range []row{
		{"nokogiri", "nokogiri-1.16.0-x86_64-linux.gem", "1.16.0-x86_64-linux"},
		{"nokogiri", "nokogiri-1.16.0.gem", "1.16.0"},
		{"nokogiri", "other-1.16.0.gem", ""},
	} {
		got, ok := fileversion.RubyGemsRelease(r.name, r.path)
		if (r.want == "") == ok || got != r.want {
			t.Errorf("RubyGemsRelease(%q, %q) = (%q, %v), want %q", r.name, r.path, got, ok, r.want)
		}
	}
}

func TestPyPIStem(t *testing.T) {
	for _, tc := range []struct {
		file, stem string
		wheel, ok  bool
	}{
		{"foo-1.0-py3-none-any.whl", "foo-1.0-py3-none-any", true, true},
		{"foo-1.0-py3-none-any.whl.metadata", "foo-1.0-py3-none-any", true, true},
		{"foo-1.0.tar.gz.asc", "foo-1.0", false, true},
		{"foo-1.0.tgz", "foo-1.0", false, true},
		{"foo-1.0.exe", "", false, false},
		{"foo-1.0.rpm", "", false, false},
		{".whl", "", false, false},
		{"", "", false, false},
	} {
		stem, wheel, ok := fileversion.PyPIStem(tc.file)
		if stem != tc.stem || wheel != tc.wheel || ok != tc.ok {
			t.Errorf("PyPIStem(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.file, stem, wheel, ok, tc.stem, tc.wheel, tc.ok)
		}
	}
}

// An ecosystem that carries its version some other way has nothing to
// recover.
func TestOf_OtherEcosystemsHaveNoVersionInTheirFileName(t *testing.T) {
	for _, eco := range []string{"maven", "go", "cargo", "nuget", "composer", "docker", "helm", "terraform", "apt", "rpm", "apk", ""} {
		if v, ok := fileversion.Of(eco, "left-pad", "left-pad-1.3.0.tgz"); ok || v != "" {
			t.Errorf("Of(%q) = (%q, %v), want no version", eco, v, ok)
		}
	}
}
