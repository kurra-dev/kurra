package config

import "testing"

func TestParseOCIMirrors_Empty(t *testing.T) {
	mirrors, err := ParseOCIMirrors("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mirrors != nil {
		t.Fatalf("expected no mirrors for empty input, got %+v", mirrors)
	}
}

func TestParseOCIMirrors_Single(t *testing.T) {
	mirrors, err := ParseOCIMirrors("docker:5401:registry-1.docker.io")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []OCIMirror{{Name: "docker", Addr: ":5401", Upstream: "registry-1.docker.io"}}
	if len(mirrors) != 1 || mirrors[0] != want[0] {
		t.Fatalf("got %+v, want %+v", mirrors, want)
	}
}

func TestParseOCIMirrors_Multiple(t *testing.T) {
	mirrors, err := ParseOCIMirrors("docker:5401:registry-1.docker.io,helm:5402:ghcr.io")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []OCIMirror{
		{Name: "docker", Addr: ":5401", Upstream: "registry-1.docker.io"},
		{Name: "helm", Addr: ":5402", Upstream: "ghcr.io"},
	}
	if len(mirrors) != 2 || mirrors[0] != want[0] || mirrors[1] != want[1] {
		t.Fatalf("got %+v, want %+v", mirrors, want)
	}
}

func TestParseOCIMirrors_Invalid(t *testing.T) {
	cases := []string{
		"docker:5401",                  // missing upstream
		"docker",                       // missing port and upstream
		"docker::registry-1.docker.io", // empty port
		":5401:registry-1.docker.io",   // empty name
		"docker:5401:",                 // empty upstream
	}
	for _, c := range cases {
		if _, err := ParseOCIMirrors(c); err == nil {
			t.Errorf("ParseOCIMirrors(%q): expected an error, got none", c)
		}
	}
}
