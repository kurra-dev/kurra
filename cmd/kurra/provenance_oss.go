//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
)

// newProvenanceExtension is nil in the OSS build — verifying SLSA/in-toto
// build provenance for self-produced artifacts is an enterprise-only
// capability. See the enterprise-tagged twin of this file and
// the SLSA attestation design.
func newProvenanceExtension(database *bun.DB, gateway *cache.Gateway, entitlementChecker entitlement.Checker) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), ingester any, reader api.ProvenanceReader) {
	return nil, nil, nil
}
