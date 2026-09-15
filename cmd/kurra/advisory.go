package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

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

			if err := gateway.WaitUpstream(ctx, art, adapter); err != nil {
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
