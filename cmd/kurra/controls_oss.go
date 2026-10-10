//go:build !enterprise

package main

import "github.com/kurra-dev/kurra/internal/cache"

// requiredControls are the gateway controls the open-source build always wires.
// The enterprise-only ones (governance, minimum age, signature and attestation
// policy, typosquat detection) are absent here by design.
var requiredControls = []cache.Control{
	cache.ControlSettings,
	cache.ControlCatalog,
	cache.ControlRefusalIndex,
	cache.ControlCredentials,
	cache.ControlSignatureRecords,
	cache.ControlUpstreamQuota,
	cache.ControlHealth,
}
