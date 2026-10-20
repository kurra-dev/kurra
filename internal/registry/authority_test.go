package registry_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/apk"
	"github.com/kurra-dev/kurra/internal/registry/apt"
	"github.com/kurra-dev/kurra/internal/registry/cargo"
	"github.com/kurra-dev/kurra/internal/registry/composer"
	"github.com/kurra-dev/kurra/internal/registry/gomod"
	"github.com/kurra-dev/kurra/internal/registry/helmrepo"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/registry/nuget"
	"github.com/kurra-dev/kurra/internal/registry/pypi"
	"github.com/kurra-dev/kurra/internal/registry/rpm"
	"github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/registry/terraform"
)

// Every adapter that states release times declares who states them. A new
// adapter's class is a reviewed line here.
func TestReleaseTimeAuthority_EveryAdapterDeclaresItsClass(t *testing.T) {
	for name, tc := range map[string]struct {
		adapter registry.ReleaseTimeAdapter
		want    registry.TimeAuthority
	}{
		"npm":       {npm.NewForUpstream("", nil), registry.TimeByRegistry},
		"pypi":      {pypi.NewForUpstream("", nil), registry.TimeByRegistry},
		"cargo":     {cargo.NewForUpstream("", nil), registry.TimeByRegistry},
		"rubygems":  {rubygems.NewForUpstream("", nil), registry.TimeByRegistry},
		"nuget":     {nuget.NewForUpstream("", nil), registry.TimeByRegistry},
		"terraform": {terraform.NewForUpstream("", nil), registry.TimeByRegistry},
		"maven":     {maven.NewForUpstream("", nil), registry.TimeByRepository},
		"apt":       {apt.NewForUpstream("", nil), registry.TimeByRepository},
		"rpm":       {rpm.NewForUpstream("", nil), registry.TimeByRepository},
		"go":        {gomod.NewForUpstream("", nil), registry.TimeByPublisher},
		"apk":       {apk.NewForUpstream("", nil), registry.TimeByPublisher},
		"helm":      {helmrepo.NewForUpstream("", nil), registry.TimeByPublisher},
		"composer":  {composer.NewForUpstream("", nil), registry.TimeByPublisher},
	} {
		if got := tc.adapter.ReleaseTimeAuthority(); got != tc.want {
			t.Errorf("%s: ReleaseTimeAuthority() = %v, want %v", name, got, tc.want)
		}
	}
}

func TestTimeAuthority_OnlyPublisherStatedTimesAreAsserted(t *testing.T) {
	for a, want := range map[registry.TimeAuthority]bool{
		registry.TimeUnspecified:  true,
		registry.TimeByPublisher:  true,
		registry.TimeByRegistry:   false,
		registry.TimeByRepository: false,
	} {
		if a.Asserted() != want {
			t.Errorf("%v.Asserted() = %v, want %v", a, a.Asserted(), want)
		}
	}
}
