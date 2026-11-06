package registries

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

func TestKindsFor(t *testing.T) {
	if got := kindsFor(ecosystem.Descriptor{ID: "mirroronly"}); !slices.Equal(got, []Kind{KindMirror}) {
		t.Errorf("mirror-only descriptor: kinds = %v, want [mirror]", got)
	}
	if got := kindsFor(ecosystem.Descriptor{ID: "both", HostedCapable: true}); !slices.Equal(got, []Kind{KindMirror, KindHosted}) {
		t.Errorf("hosted-capable descriptor: kinds = %v, want [mirror hosted]", got)
	}
	if got := KindsFor("nope"); got != nil {
		t.Errorf("unknown ecosystem: kinds = %v, want nil", got)
	}
	if KindAllowed("nope", KindMirror) {
		t.Error("an unknown ecosystem allows a mirror")
	}
	for _, d := range ecosystem.Descriptors() {
		if !KindAllowed(d.ID, KindMirror) {
			t.Errorf("%s: mirror not allowed", d.ID)
		}
		if got := KindAllowed(d.ID, KindHosted); got != d.HostedCapable {
			t.Errorf("%s: hosted allowed = %v, want %v", d.ID, got, d.HostedCapable)
		}
	}
}
