package conformance_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/ecosystems"
	"github.com/kurra-dev/kurra/tests/conformance/ecosystems/npm"
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/scenarios"
)

func requireDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("CONFORMANCE_DOCKER") != "1" {
		t.Skip("set CONFORMANCE_DOCKER=1 to run tests that need Docker")
	}
}

func options() engine.RunOptions {
	return engine.RunOptions{
		OutDir:     os.Getenv("CONFORMANCE_ARTIFACTS"),
		Keep:       os.Getenv("CONFORMANCE_KEEP") == "1",
		KurraImage: os.Getenv("CONFORMANCE_KURRA_IMAGE"),
		Parallel:   4,
	}
}

// TestConformance runs the matrix as subtests so a single cell can be
// selected with -run, e.g.
//
//	CONFORMANCE_DOCKER=1 go test -run 'TestConformance/npm/npm@11/cache-hit' .
//
// Subtests share a runner, so stacks are reused as they are under the CLI.
func TestConformance(t *testing.T) {
	requireDocker(t)
	runner := engine.NewRunner(options())
	t.Cleanup(func() { runner.Close(context.Background()) })
	for _, cell := range engine.Matrix(ecosystems.All(), scenarios.All(), engine.Filter{}) {
		t.Run(cell.ID(), func(t *testing.T) {
			if !cell.Scenario.Serial {
				t.Parallel()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			res := runner.RunCell(ctx, cell)
			switch res.Status {
			case engine.StatusSkip:
				t.Skip(res.Message)
			case engine.StatusFail:
				t.Errorf("%s\n(artifacts: %s)", res.Message, res.Artifacts)
			}
		})
	}
}

// brokenRouting points the client straight at the public registry instead
// of the proxy.
type brokenRouting struct{ npm.Adapter }

func (b brokenRouting) Setup(env engine.ClientEnv) engine.ClientSetup {
	env.RegistryURL = "https://registry.npmjs.org/"
	env.Host = "registry.npmjs.org"
	return b.Adapter.Setup(env)
}

// TestBrokenRoutingFails is the suite's own negative control: a client that
// does not use the proxy must make the cell FAIL, with the canary naming the
// bypass, never pass by reaching the Internet.
func TestBrokenRoutingFails(t *testing.T) {
	requireDocker(t)
	var install *engine.Scenario
	for _, s := range scenarios.All() {
		if s.Name == "install-package" {
			install = s
		}
	}
	cell := engine.Cell{
		Adapter:  brokenRouting{},
		Client:   brokenRouting{}.Clients()[1],
		Scenario: install,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	runner := engine.NewRunner(options())
	defer runner.Close(context.Background())
	res := runner.RunCell(ctx, cell)
	if res.Status != engine.StatusFail {
		t.Fatalf("a client bypassing the proxy produced %q, want fail:\n%s", res.Status, res.Message)
	}
	if !strings.Contains(res.Message, "registry.npmjs.org") {
		t.Errorf("failure does not show the bypass attempt:\n%s", res.Message)
	}
}
