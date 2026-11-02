package scenario

import (
	"path/filepath"
	"testing"
)

func TestScenarioFilesLoad(t *testing.T) {
	files, err := filepath.Glob("../../scenarios/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no scenario files: %v", err)
	}
	for _, f := range files {
		s, err := Load(f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if s.Name+".json" != filepath.Base(f) {
			t.Errorf("%s: name %q does not match the file", f, s.Name)
		}
		names := map[string]bool{}
		for _, side := range s.Sides {
			names[side.Name] = true
		}
		ev := s.Eval
		for _, n := range append(append([]string{ev.Light, ev.Hits, ev.Probe, ev.OtherSide, ev.Parked, ev.Resume, ev.Overload}, ev.Heavy...), keys(ev.Tail)...) {
			if n != "" && !names[n] {
				t.Errorf("%s: eval names side %q, which the scenario does not have", f, n)
			}
		}
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestScaleAndSpecs(t *testing.T) {
	s := Scenario{Sides: []Side{{Runners: 1, RunnersPerReplica: 32}}}
	s.Scale(3)
	if s.Sides[0].Runners != 97 || s.Sides[0].RunnersPerReplica != 0 {
		t.Fatalf("scaled to %+v", s.Sides[0])
	}
	im := ImageSet{Name: "x", Host: "oci-a", Tags: 3, Layers: 7, LayerSize: 10}
	specs := im.Specs("r1")
	n := 0
	for _, sp := range specs {
		n += len(sp.Layers)
		if sp.Repo != "kfq/r1/x" {
			t.Fatalf("repo %q", sp.Repo)
		}
	}
	if len(specs) != 3 || n != 7 {
		t.Fatalf("%d tags with %d layers, want 3 with 7", len(specs), n)
	}
}
