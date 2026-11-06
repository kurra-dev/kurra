package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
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
	ecosystem.Cargo:     {"../cargohosted/publish_parity_test.go", 1},
	ecosystem.NPM:       {"../npmhosted/publish_parity_test.go", 1},
	ecosystem.PyPI:      {"../pypihosted/publish_parity_test.go", 1},
	ecosystem.Maven:     {"../mavenhosted/publish_parity_test.go", 1},
	ecosystem.NuGet:     {"../nugethosted/publish_parity_test.go", 1},
	ecosystem.Go:        {"../gomodhosted/publish_parity_test.go", 1},
	ecosystem.Terraform: {"../terraformhosted/publish_parity_test.go", 2},
	ecosystem.Helm:      {"../helmhosted/publish_parity_test.go", 2},
	ecosystem.Docker:    {"../ocihosted/publish_parity_test.go", 1},
	ecosystem.Apt:       {"../apthosted/publish_parity_test.go", 1},
	ecosystem.RPM:       {"../rpmhosted/publish_parity_test.go", 1},
	ecosystem.Apk:       {"../apkhosted/publish_parity_test.go", 1},
	ecosystem.RubyGems:  {"../rubygemshosted/publish_parity_test.go", 1},
	ecosystem.Composer:  {"../composerhosted/publish_parity_test.go", 1},
}

// hostedPublishParityPending are hosted ecosystems whose publish parity test is
// not written yet: the test fails once the file exists, so the entry cannot go
// stale.
var hostedPublishParityPending = map[ecosystem.Ecosystem]publishParityEntry{}

func TestHostedPublishParityCoversEveryHostedEcosystem(t *testing.T) {
	for _, eco := range ecosystem.HostedCapable() {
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
