package osv

import "testing"

func TestGemComparator(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0.0", 0},
		{"1.2.3", "1.2.4", -1},
		{"1.10", "1.9", 1},
		{"1.0.0.pre1", "1.0.0", -1},
		{"1.0.0.rc1", "1.0.0.pre1", 1},
		{"1.0-rc1", "1.0.pre.rc1", 0},
		{"1.0.0.a", "1.a", 0},
		{"2.0", "1.99.99", 1},
	}
	for _, c := range cases {
		got, err := gemComparator{}.Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
	}
	if _, err := (gemComparator{}).Compare("not a version", "1.0"); err == nil {
		t.Error("expected an error for a malformed version")
	}
}

func TestComposerComparator(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3", "1.2.3", 0},
		{"1.2", "1.2.0.0", 0},
		{"1.2.3", "1.2.10", -1},
		{"1.0.0-RC1", "1.0.0", -1},
		{"1.0.0-beta2", "1.0.0-beta10", -1},
		{"1.0.0-alpha1", "1.0.0-beta1", -1},
		{"1.0.0-dev", "1.0.0-alpha1", -1},
		{"1.0.0-patch1", "1.0.0", 1},
		{"1.2.3+build5", "1.2.3", 0},
		{"2.0.0", "1.9.9.9", 1},
	}
	for _, c := range cases {
		got, err := composerComparator{}.Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
	}
	if _, err := (composerComparator{}).Compare("dev-main", "1.0.0"); err == nil {
		t.Error("expected an error for a branch version")
	}
}
