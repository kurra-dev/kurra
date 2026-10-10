//go:build enterprise

package main

import "github.com/kurra-dev/kurra/internal/cache"

// requiredControls are the gateway controls an enterprise build always wires:
// everything the open-source build does, plus the governance checks, each of
// which decides per organization whether it applies but must always be present.
var requiredControls = []cache.Control{
	cache.ControlSettings,
	cache.ControlCatalog,
	cache.ControlRefusalIndex,
	cache.ControlCredentials,
	cache.ControlSignatureRecords,
	cache.ControlUpstreamQuota,
	cache.ControlHealth,
	cache.ControlBlocklist,
	cache.ControlMinAge,
	cache.ControlSignaturePolicy,
	cache.ControlAttestationPol,
	cache.ControlReputation,
}
