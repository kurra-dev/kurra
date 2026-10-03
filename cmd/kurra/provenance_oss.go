//go:build !enterprise

package main

import (
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/pypihosted"
)

// pypiProvenanceIngester is nil in the OSS build, like
// npmProvenanceIngester.
func pypiProvenanceIngester(ingester any) pypihosted.ProvenanceIngester {
	return nil
}

// mavenProvenanceIngester is nil in the OSS build, like
// npmProvenanceIngester.
func mavenProvenanceIngester(ingester any) mavenhosted.ProvenanceIngester {
	return nil
}

// npmProvenanceIngester is nil in the OSS build: there is no provenance
// verifier to hand the hosted npm publish path.
func npmProvenanceIngester(ingester any) npmhosted.ProvenanceIngester {
	return nil
}

// newProvenanceExtension is nil in the OSS build — verifying SLSA/in-toto
// build provenance for self-produced artifacts is an enterprise-only
// capability. See the enterprise-tagged twin of this file and
// the SLSA attestation design.
func newProvenanceExtension(database *bun.DB, gateway *cache.Gateway, entitlementChecker entitlement.Checker) (extendRoutes func(engine *gin.Engine, admin *gin.RouterGroup, deps api.Deps), ingester any, reader api.ProvenanceReader) {
	return nil, nil, nil
}
