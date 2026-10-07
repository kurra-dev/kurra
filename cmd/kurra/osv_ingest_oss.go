//go:build !enterprise

package main

import (
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// newOSVIngestExtension does nothing in the OSS build — proactive
// background OSV sync is an enterprise-only capability (internal/osv's
// data model and Store stay OSS-core regardless — see its package doc).
func newOSVIngestExtension(
	reg *jobqueue.Registry,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
) {
}
