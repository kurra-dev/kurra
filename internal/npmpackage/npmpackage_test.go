package npmpackage

import (
	"errors"
	"testing"
)

func TestRevString_RoundTripsThroughParseRev(t *testing.T) {
	for _, rev := range []int64{1, 2, 17, 123456} {
		pkg := Package{ID: "pkg-1", Rev: rev}
		s := RevString(pkg)
		got, ok := ParseRev(s)
		if !ok || got != rev {
			t.Fatalf("ParseRev(%q) = %d, %v; want %d", s, got, ok, rev)
		}
	}
	if RevString(Package{ID: "a", Rev: 3}) == RevString(Package{ID: "b", Rev: 3}) {
		t.Fatal("two packages at the same rev share a _rev")
	}
}

func TestTarballFilenameRoundTrips(t *testing.T) {
	for _, tt := range []struct{ name, version, file string }{
		{"left-pad", "1.0.0", "left-pad-1.0.0.tgz"},
		{"@acme/widget", "1.2.3-beta.1", "widget-1.2.3-beta.1.tgz"},
		{"left-pad", "v1.0.0", "left-pad-v1.0.0.tgz"},
	} {
		if got := TarballFilename(tt.name, tt.version); got != tt.file {
			t.Errorf("TarballFilename(%q, %q) = %q, want %q", tt.name, tt.version, got, tt.file)
		}
		if got, ok := VersionFromTarball(tt.name, tt.file); !ok || got != tt.version {
			t.Errorf("VersionFromTarball(%q, %q) = %q, %v; want %q", tt.name, tt.file, got, ok, tt.version)
		}
	}
	for _, file := range []string{"", "left-pad-.tgz", "other-1.0.0.tgz", "left-pad-1.0.0.zip", "left-pad-1.0.0"} {
		if got, ok := VersionFromTarball("left-pad", file); ok {
			t.Errorf("VersionFromTarball(left-pad, %q) = %q, want no match", file, got)
		}
	}
}

func TestLatestVersion(t *testing.T) {
	for _, tt := range []struct {
		versions []string
		want     string
	}{
		{nil, ""},
		{[]string{"1.0.0", "1.10.0", "1.2.0"}, "1.10.0"},
		{[]string{"1.0.0", "2.0.0-beta.1"}, "1.0.0"},
		{[]string{"2.0.0-beta.1", "2.0.0-rc.1"}, "2.0.0-rc.1"},
		{[]string{"not-a-version", "0.1.0"}, "0.1.0"},
	} {
		if got := LatestVersion(tt.versions); got != tt.want {
			t.Errorf("LatestVersion(%v) = %q, want %q", tt.versions, got, tt.want)
		}
	}
}

func TestTagsAfterRemoval(t *testing.T) {
	current := map[string]string{"latest": "1.2.0", "next": "2.0.0-beta.1", "old": "1.0.0"}
	removed := map[string]bool{"1.2.0": true}
	remaining := []string{"1.0.0", "1.1.0", "2.0.0-beta.1"}

	got, err := TagsAfterRemoval(current, removed, remaining, nil)
	if err != nil || got["latest"] != "1.1.0" || got["next"] != "2.0.0-beta.1" || got["old"] != "1.0.0" || len(got) != 3 {
		t.Fatalf("tags = %v, %v; want latest recomputed to the highest stable version", got, err)
	}
	if current["latest"] != "1.2.0" {
		t.Fatal("the current tags were modified")
	}

	got, err = TagsAfterRemoval(current, removed, remaining, map[string]string{"latest": "1.0.0"})
	if err != nil || got["latest"] != "1.0.0" || len(got) != 1 {
		t.Fatalf("explicit tags = %v, %v", got, err)
	}
	if _, err := TagsAfterRemoval(current, removed, remaining, map[string]string{"latest": "1.2.0"}); !errors.Is(err, ErrInvalidDistTag) {
		t.Fatalf("explicit tag at a removed version: err = %v, want ErrInvalidDistTag", err)
	}

	// Nothing left: no latest at all.
	got, err = TagsAfterRemoval(current, map[string]bool{"1.0.0": true, "1.2.0": true, "2.0.0-beta.1": true}, nil, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("tags with no versions left = %v, %v", got, err)
	}
}

func TestParseRev(t *testing.T) {
	for s, want := range map[string]int64{"1-kurra": 1, "42-abcdef": 42, "7-": 7} {
		if got, ok := ParseRev(s); !ok || got != want {
			t.Errorf("ParseRev(%q) = %d, %v; want %d", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "1", "x-abc", "0-abc", "-1-abc", "1.5-abc"} {
		if _, ok := ParseRev(s); ok {
			t.Errorf("ParseRev(%q) accepted", s)
		}
	}
}
