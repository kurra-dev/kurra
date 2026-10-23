package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Every hosted ecosystem's publish path asks governance once per accepted
// publish request and honours the answer, and each proves it against the
// shared contract in internal/hostedparity (RunPublish). The ecosystems'
// fixtures live in their own packages, so the cases run there; this table
// keeps the list honest. runs is how many RunPublish calls the file holds:
// Terraform publishes modules and providers, and Helm takes an upload and a
// native push.
type publishParityEntry struct {
	path string
	runs int
}

var hostedPublishParityTests = map[ecosystem.Ecosystem]publishParityEntry{
	registries.Cargo:     {"../cargohosted/publish_parity_test.go", 1},
	registries.NPM:       {"../npmhosted/publish_parity_test.go", 1},
	registries.PyPI:      {"../pypihosted/publish_parity_test.go", 1},
	registries.Maven:     {"../mavenhosted/publish_parity_test.go", 1},
	registries.NuGet:     {"../nugethosted/publish_parity_test.go", 1},
	registries.Go:        {"../gomodhosted/publish_parity_test.go", 1},
	registries.Terraform: {"../terraformhosted/publish_parity_test.go", 2},
	registries.Helm:      {"../helmhosted/publish_parity_test.go", 2},
	registries.Docker:    {"../ocihosted/publish_parity_test.go", 1},
	registries.Apt:       {"../apthosted/publish_parity_test.go", 1},
	registries.RPM:       {"../rpmhosted/publish_parity_test.go", 1},
	registries.Apk:       {"../apkhosted/publish_parity_test.go", 1},
	registries.RubyGems:  {"../rubygemshosted/publish_parity_test.go", 1},
	registries.Composer:  {"../composerhosted/publish_parity_test.go", 1},
}

// hostedPublishParityPending are hosted ecosystems whose publish parity test is
// not written yet: the test fails once the file exists, so the entry cannot go
// stale.
var hostedPublishParityPending = map[ecosystem.Ecosystem]publishParityEntry{}

func TestHostedPublishParityCoversEveryHostedEcosystem(t *testing.T) {
	for _, eco := range ecosystem.All {
		_, covered := hostedPublishParityTests[eco]
		_, pending := hostedPublishParityPending[eco]
		if !covered && !pending {
			t.Errorf("hosted ecosystem %s has no publish parity test: add it to hostedPublishParityTests", eco)
		}
	}
	for eco, entry := range hostedPublishParityTests {
		src, err := os.ReadFile(entry.path)
		if err != nil {
			t.Errorf("%s: %v", eco, err)
			continue
		}
		if got := strings.Count(string(src), "hostedparity.RunPublish("); got < entry.runs {
			t.Errorf("%s: %s runs the shared publish contract (hostedparity.RunPublish) %d times, want %d", eco, entry.path, got, entry.runs)
		}
	}
	for eco, entry := range hostedPublishParityPending {
		if _, covered := hostedPublishParityTests[eco]; covered {
			t.Errorf("%s is both covered and pending", eco)
		}
		if _, err := os.Stat(entry.path); err == nil {
			t.Errorf("%s: %s exists; move %s to hostedPublishParityTests", eco, entry.path, eco)
		} else {
			t.Logf("%s: no publish parity test yet (%s)", eco, entry.path)
		}
	}
}
