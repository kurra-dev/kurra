package stack

import "testing"

func TestProfileByName(t *testing.T) {
	if p, ok := ProfileByName(""); !ok || p.Name != "default" || !p.Enterprise {
		t.Fatalf("empty name = %+v, %v; want the default, on the enterprise build", p, ok)
	}
	if p, ok := ProfileByName("enterprise"); !ok || p.Name != "default" {
		t.Fatalf("enterprise = %+v, %v; want the default under its former name", p, ok)
	}
	for _, name := range []string{"default", "enterprise-public", "short-presign"} {
		if _, ok := ProfileByName(name); !ok {
			t.Errorf("profile %q missing", name)
		}
	}
	if _, ok := ProfileByName("nope"); ok {
		t.Error("unknown profile resolved")
	}
}

func TestProfilesAreDistinctAndConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Profiles {
		if seen[p.Name] {
			t.Errorf("duplicate profile %q", p.Name)
		}
		seen[p.Name] = true
		if !p.Enterprise {
			t.Errorf("%s: every profile runs the enterprise build, which the mirror count of a scenario needs", p.Name)
		}
	}
	if p, _ := ProfileByName("short-presign"); p.Env["KURRA_PRESIGN_TTL"] == "" {
		t.Error("short-presign must set a presign lifetime")
	}
}

func TestTreeSpecs(t *testing.T) {
	if got := treeSpecs(nil); len(got) != 1 || got[0] != "HEAD^{tree}" {
		t.Errorf("no pathspecs = %v", got)
	}
	got := treeSpecs([]string{"cmd", "internal/", ":!tests", "go.mod"})
	want := []string{"HEAD:cmd", "HEAD:internal", "HEAD:go.mod"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("spec %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestAPIErrorStatus(t *testing.T) {
	err := error(&APIError{Method: "POST", Path: "/x", Status: 409, Body: "conflict"})
	if StatusOf(err) != 409 {
		t.Errorf("StatusOf = %d", StatusOf(err))
	}
	if StatusOf(nil) != 0 || StatusOf(errString("plain")) != 0 {
		t.Error("StatusOf must be 0 for non-API errors")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
