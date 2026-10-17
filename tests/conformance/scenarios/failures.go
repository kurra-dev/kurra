package scenarios

import (
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

// metadataFault runs an install of the simple fixture with fault applied to
// the package's upstream metadata, and requires a clean failure: non-zero
// exit, nothing half-installed, and no attempt to go around the proxy
// (checked for every scenario by the runner).
func metadataFault(name, fault, description string, retry retryExpect) *engine.Scenario {
	return &engine.Scenario{
		Name:        name,
		Category:    "failures",
		Description: description,
		Run: func(c *engine.Ctx) {
			res := artifactResource(c.Fixture(engine.FixtureSimple))
			c.Fault(fixture.Rule{Path: res.Metadata, Fault: fault})
			run := c.Run(engine.OpInstall, engine.FixtureSimple)
			engine.RequireFailure(c.T, run)
			engine.RequireNoPartialInstall(c.T, c, run.Ref)
			engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			// An index that kurra passes on line by line is the client's to
			// reject, so a malformed one may still be answered 200.
			if fault != "badjson" || c.Adapter.Supports(engine.CapValidatesMetadata) {
				engine.RequireNoProxyRequest(c.T, run, meta(c, res).Status(200))
			}
			engine.RequireNoProxyRequest(c.T, run, artifact(c, res).Status(200))
			requireRetryBehaviour(c, run, retry)
			c.T.Logf("%s: client made %d proxy request(s) before giving up", name, len(run.Proxy))
		},
	}
}

// retryExpect is whether the client should ask again after the failure. kurra
// does not decide that, but the status it answers with does: a transient
// failure must look transient (5xx, 429) and a final one final (4xx).
type retryExpect int

const (
	retryUnchecked retryExpect = iota
	retries
	// retriesRateLimit is retries for a client that retries a 429 at all; pip,
	// for one, does not.
	retriesRateLimit
	givesUp
)

func requireRetryBehaviour(c *engine.Ctx, run *engine.Run, want retryExpect) {
	c.T.Helper()
	listing := meta(c, artifactResource(run.Ref))
	switch want {
	case retriesRateLimit:
		if c.Adapter.Supports(engine.CapRetries429) {
			engine.RequireRetried(c.T, run, listing)
		}
	case retries:
		// A client that turns to another endpoint after a failed lookup
		// does not ask again for the same thing.
		if !c.Adapter.Supports(engine.CapFallsBack) {
			engine.RequireRetried(c.T, run, listing)
		}
	case givesUp:
		// An ecosystem that tells the client the upstream's refusal ends the
		// request; one that answers 502 for it leaves the retry to the client.
		switch {
		case c.Adapter.Supports(engine.CapUpstreamRefusalStatus):
			engine.RequireNotRetried(c.T, run, listing)
		case c.Adapter.Supports(engine.CapUpstreamRefusalAs403):
			engine.RequireProxyRequest(c.T, run, listing.Status(http.StatusForbidden))
		default:
			engine.RequireProxyRequest(c.T, run, listing.Status(http.StatusBadGateway))
		}
	}
}

func failureScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "upstream-404",
			Category:    "failures",
			Description: "A package that does not exist fails cleanly with a 404 from the proxy.",
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureMissing)
				engine.RequireFailure(c.T, run)
				engine.RequireProxyRequest(c.T, run, meta(c, run.Ref.Resources[0]).Status(404))
				if !c.Adapter.Supports(engine.CapRepeatsLookups) {
					engine.RequireNotRetried(c.T, run, meta(c, run.Ref.Resources[0]))
				}
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		metadataFault("upstream-401", "status:401", "An upstream that rejects kurra's credentials fails the client without exposing partial state, and is not retried as if transient.", givesUp),
		metadataFault("upstream-403", "status:403", "An upstream that forbids the package fails the client cleanly, and is not retried as if transient.", givesUp),
		metadataFault("upstream-429", "status:429", "An upstream rate limit fails the client cleanly after it retries.", retriesRateLimit),
		metadataFault("upstream-500", "status:500", "An upstream server error fails the client cleanly after it retries.", retries),
		metadataFault("upstream-502", "status:502", "An upstream bad-gateway fails the client cleanly after it retries.", retries),
		metadataFault("upstream-503", "status:503", "An upstream outage fails the client cleanly after it retries.", retries),
		metadataFault("connection-reset", "reset", "A connection reset by the upstream fails the client cleanly after it retries.", retries),
		metadataFault("invalid-metadata", "badjson", "Malformed upstream metadata fails the client cleanly.", retryUnchecked),
		{
			Name:        "upstream-timeout",
			Category:    "failures",
			Description: "An upstream that never answers fails the client within its own timeout, not hanging forever.",
			Serial:      true,
			Run: func(c *engine.Ctx) {
				c.Fault(fixture.Rule{Path: "/**", Fault: "timeout"})
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				if run.Exec.TimedOut {
					c.T.Errorf("client hung until the harness timeout:\n%s", run.Describe())
					c.T.FailNow()
				}
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "slow-response",
			Category:    "failures",
			Description: "A slow but successful upstream still installs.",
			Serial:      true,
			Run: func(c *engine.Ctx) {
				c.Fault(fixture.Rule{Path: "/**", Fault: "slow", Delay: 2 * time.Second})
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Intact)
			},
		},
		{
			Name:        "partial-download",
			Category:    "failures",
			Description: "A truncated artifact fails the install, leaves nothing half-installed, and is not cached.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureLarge)
				res := artifactResource(ref)
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "truncate"})
				run := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireFailure(c.T, run)
				engine.RequireNoPartialInstall(c.T, c, ref)

				// The failure must not poison the cache: with the fault gone
				// a fresh client installs the real bytes from the upstream.
				c.Fault()
				c.FreshClient()
				retry := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, retry)
				// Fetched from the upstream afresh: a client that asked with HEAD
				// first has filled the cache before its GET.
				engine.RequireUpstreamRequest(c.T, retry, upstreamArtifact(res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "corrupt-artifact",
			Category:    "failures",
			Description: "An artifact whose bytes do not match its published digest is rejected and never cached.",
			Needs:       []engine.Capability{engine.CapIntegrity},
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				c.Fault(fixture.Rule{Path: res.UpstreamPath(), Fault: "corrupt"})
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireFailure(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Absent)

				c.Fault()
				c.FreshClient()
				retry := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, retry)
				// Fetched from the upstream afresh: a client that asked with HEAD
				// first has filled the cache before its GET.
				engine.RequireUpstreamRequest(c.T, retry, upstreamArtifact(res))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "checksum-failure",
			Category:    "failures",
			Description: "A package whose metadata advertises the wrong digest fails the install.",
			Needs:       []engine.Capability{engine.CapIntegrity},
			Run: func(c *engine.Ctx) {
				run := c.Run(engine.OpInstall, engine.FixtureBadIntegrity)
				engine.RequireFailure(c.T, run)
				engine.RequirePresence(c.T, c, run.Ref, engine.Absent)
			},
		},
		{
			Name:        "redirect",
			Category:    "failures",
			Description: "An upstream redirect is followed by the proxy; the client never sees it and never leaves the proxy.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				c.Fault(fixture.Rule{Path: res.Metadata, Fault: "redirect:" + c.Scope.FixtureURL() + res.Metadata + "?r=1", Count: 1})
				run := c.Run(engine.OpInstall, engine.FixtureSimple)
				engine.RequireSuccess(c.T, run)
				engine.RequireNoProxyRequest(c.T, run, trace.Req("/**").Status(302))
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
	}
}
