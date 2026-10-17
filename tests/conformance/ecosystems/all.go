// Package ecosystems lists every adapter the conformance suite knows.
package ecosystems

import (
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/apk"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/apt"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/cargo"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/composer"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/docker"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/gomod"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/helm"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/helmoci"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/maven"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/npm"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/nuget"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/pypi"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/rpm"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/rubygems"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/terraform"
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

// All returns the registered adapters.
func All() []engine.Adapter {
	return []engine.Adapter{npm.Adapter{}, cargo.Adapter{}, nuget.Adapter{}, pypi.Adapter{}, rubygems.Adapter{}, composer.Adapter{}, gomod.Adapter{}, maven.Adapter{}, terraform.Adapter{}, helm.Adapter{}, helmoci.Adapter{}, docker.Adapter{}, apt.Adapter{}, apk.Adapter{}, rpm.Adapter{}}
}
