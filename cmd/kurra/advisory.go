package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

// asyncAdvisoryOnChange wraps onChange (advisory.Resolver.OnChange-
// shaped — nil in the OSS build, where newAdvisoryQuarantineExtension
// never builds one) so it's dispatched on its own detached goroutine
// and context rather than running inline on Resolver.Resolve's calling
// goroutine — see main.go's comment at the advisoryResolver.OnChange
// assignment for why. Same context-severance posture as
// cache.Gateway.populate (internal/cache/cache.go's doc comment there is
// the precedent), just with an explicit bound
// (advisoryOnChangeAsyncTimeout) instead of populate's implicit one.
//
// Returns nil, unchanged, when onChange itself is nil (OSS build) —
// Resolver.OnChange being nil is itself Resolver's own no-op signal
// (see its doc), so wrapping a nil into a non-nil closure would turn
// that into a wasted goroutine spawn on every cacheable miss.
func asyncAdvisoryOnChange(
	onChange func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage),
	logger *slog.Logger,
) func(ctx context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
	if onChange == nil {
		return nil
	}
	return func(_ context.Context, ecosystem string, nv advisory.NameVersion, hadOld bool, oldAdvisories, newAdvisories json.RawMessage) {
		//nolint:gosec // G118: context.Background() is deliberate here, not an oversight — this fan-out must outlive the triggering request (see the doc comment above and cache.Gateway.populate's identical posture)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), advisoryOnChangeAsyncTimeout)
			defer cancel()
			onChange(ctx, ecosystem, nv, hadOld, oldAdvisories, newAdvisories)
			if ctx.Err() != nil && logger != nil {
				// onChange itself already logs a page/tenant-level failure
				// as it walks (see newAdvisoryQuarantineOnChange's doc);
				// this only catches the case where advisoryOnChangeAsyncTimeout
				// was hit before the whole fan-out finished — the fan-out
				// wasn't necessarily aborted (per-call DB errors from a
				// cancelled context are themselves logged and skipped, not
				// treated specially), just possibly incomplete.
				logger.WarnContext(context.Background(), "advisory: async OnChange dispatch exceeded its timeout, fan-out may be incomplete",
					"ecosystem", ecosystem, "name", nv.Name, "version", nv.Version, "timeout", advisoryOnChangeAsyncTimeout)
			}
		}()
	}
}

// newNpmAdvisoryFetchBatch builds advisory.Resolver's upstream batch-
// fetch closure — the one piece of this whole feature that talks
// HTTP/registry.npmjs.org's wire protocol, kept here (not
// internal/advisory itself) so that package stays testable without a
// fake HTTP server, per its own doc.
//
// Rate-limited against the same per-upstream budget every other npm
// fetch shares (gateway.WaitUpstream); deliberately unauthenticated
// (cred: nil) — verified live that registry.npmjs.org's advisories/bulk
// endpoint answers anonymously, and since this fetch's result is
// written into the shared cache for every tenant to read (not just
// whichever tenant's request happened to trigger the miss), there's no
// single tenant's outbound credential that's correct to spend on it.
func newNpmAdvisoryFetchBatch(gateway *cache.Gateway, adapter *npm.Adapter) advisory.BatchFetchFunc {
	art := registry.Artifact{Ecosystem: "npm"}

	return func(ctx context.Context, pairs []advisory.NameVersion) (map[advisory.NameVersion]json.RawMessage, error) {
		result := make(map[advisory.NameVersion]json.RawMessage, len(pairs))

		// advisories/bulk's response is keyed by package name only, not
		// name+version — see advisory.SplitForUpstream's doc for why a
		// chunk containing more than one version of the same package
		// can't just be sent as a single request body.
		for _, group := range advisory.SplitForUpstream(pairs) {
			if len(group) == 0 {
				continue
			}

			body := make(map[string][]string, len(group))
			versionOf := make(map[string]string, len(group))
			for _, p := range group {
				body[p.Name] = []string{p.Version}
				versionOf[p.Name] = p.Version
			}
			payload, err := json.Marshal(body)
			if err != nil {
				return nil, fmt.Errorf("advisory: marshal upstream request: %w", err)
			}

			// Shared cache, no tenant: it gets its own tenant-less bucket.
			if err := gateway.WaitUpstream(ctx, auth.Principal{}, art, adapter); err != nil {
				return nil, fmt.Errorf("advisory: rate limit wait: %w", err)
			}

			res, err := adapter.FetchSecurityJSON(ctx, nil, "advisories/bulk", payload)
			if err != nil {
				return nil, fmt.Errorf("advisory: upstream fetch: %w", err)
			}
			if res.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("advisory: upstream status %d", res.StatusCode)
			}

			var parsed map[string]json.RawMessage
			if err := json.Unmarshal(res.Body, &parsed); err != nil {
				return nil, fmt.Errorf("advisory: decode upstream response: %w", err)
			}
			for name, advisories := range parsed {
				version, ok := versionOf[name]
				if !ok {
					continue // upstream returned a package we didn't ask about
				}
				result[advisory.NameVersion{Name: name, Version: version}] = advisories
			}
		}

		return result, nil
	}
}
