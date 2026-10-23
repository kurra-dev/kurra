// Package pypihosted serves the PyPI registries of kind hosted: kurra is the
// origin for what is uploaded to them, and a miss is a 404, never a fetch
// from pypi.org. See kurra's docs/pypi/README.md. Handler satisfies
// api.PyPIHosted.
package pypihosted

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/usage"
)

// pypiPublishedEcosystem is the ecosystem name uploaded files carry in the
// catalog and provenance records, distinct from the mirror's "pypi". Reads
// are metered under the registry's own ecosystem.
const pypiPublishedEcosystem = "pypi-published"

// Handler serves hosted PyPI registries from a Store, a Gateway (for file
// storage) and Usage (for metering).
type Handler struct {
	Store   pypipackage.Store
	Gateway *cache.Gateway
	// Usage meters file downloads when Governance is nil.
	Usage usage.Store
	// Entitlement gates uploads behind entitlement.FeatureHostedRegistry —
	// see requireHostedLicensed. Reads, yank and release removal are never
	// gated. Required: a nil Entitlement is a caller bug, not "unlicensed."
	Entitlement entitlement.Checker
	// Governance meters reads and records the audit event of every upload,
	// yank, unyank and removal. nil skips auditing and meters through Usage.
	Governance hosted.Governance
	// Reservations holds each registry's reserved names, which strict mode
	// checks an upload against. Required: uploading is refused without it,
	// because a missing store must not read as "nothing is reserved".
	Reservations reservations.Store
	// EverHosted records every project uploaded, which feeds the tenant's
	// mirror deny list (the reservations.Denier also drops its cached
	// decisions). nil skips recording.
	EverHosted EverHostedRecorder
	// Guardrail refuses uploading a name a mirror of the tenant already
	// serves. nil skips it.
	Guardrail *reservations.Guardrail
	// Provenance verifies the PEP 740 attestations an upload carries. nil
	// means there is no verifier: attestations are stored but never
	// verified, and a registry whose policy is require-valid refuses every
	// upload.
	Provenance ProvenanceIngester
	// MaxUploadBytes caps an uploaded file; 0 means
	// config.DefaultPyPIMaxUploadBytes.
	MaxUploadBytes int64
	// BaseURL is the instance's public base URL (KURRA_BASE_URL); the file
	// URLs in an index are built on it.
	BaseURL string
}

// Governed reports whether the handler was built with a Governance.
func (e *Handler) Governed() bool { return e.Governance != nil }

func (e *Handler) maxUploadBytes() int64 {
	if e.MaxUploadBytes > 0 {
		return e.MaxUploadBytes
	}
	return config.DefaultPyPIMaxUploadBytes
}

var _ api.PyPIHosted = (*Handler)(nil)

// requireHostedLicensed answers 403 (a plain-text body, which is what
// twine prints) unless the organization holds the hosted-registry
// entitlement. Called only for uploads: reads and removal stay available
// to a lapsed organization.
func (e *Handler) requireHostedLicensed(c *gin.Context) bool {
	orgID := api.PrincipalFrom(c).OrganizationID
	licensed, err := e.Entitlement.HasFeature(c.Request.Context(), orgID, entitlement.FeatureHostedRegistry)
	if err != nil {
		c.String(http.StatusInternalServerError, "entitlement lookup failed: %v", err)
		return false
	}
	if !licensed {
		e.refuseUpload(c, api.RegistryFrom(c), "", http.StatusForbidden, "hosted PyPI publishing is not licensed for this organization")
		return false
	}
	return true
}

// principalActor is the audit actor of an authenticated principal.
func principalActor(p auth.Principal) string {
	return p.Actor()
}

// report records ev through the governance seam; an audit failure is logged,
// it cannot undo the write that already happened.
func (e *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if e.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	if err := e.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "pypi hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}
