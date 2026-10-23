package pypihosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// EverHostedRecorder is the ever-hosted record's write side
// (*reservations.Denier, which also drops its cached deny decisions).
type EverHostedRecorder interface {
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error)
}

// everHostedRetries and everHostedRetryDelay bound how hard an upload tries
// to record its name before giving up and leaving it to the next upload.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for PyPI.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// checkReserved applies strict mode: with it on (the default) a name no
// reservation of the registry covers is refused with 403 and a plain-text
// body, which is what twine prints. It reports whether the upload may
// continue.
func (e *Handler) checkReserved(c *gin.Context, reg registries.Registry, name string) bool {
	if e.Reservations == nil {
		e.refuseUpload(c, reg, name, http.StatusInternalServerError, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(c.Request.Context(), e.Reservations, reg, name)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "pypi upload: reservation lookup failed", "name", name, "registry_id", reg.ID, "err", err)
		e.refuseUpload(c, reg, name, http.StatusInternalServerError, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	e.refuseUpload(c, reg, name, http.StatusForbidden,
		"No reservation of this registry covers the project "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve the name on the registry, or turn strict mode off. Nothing was uploaded.")
	return false
}

// checkGovernance asks the registry's governance whether the upload may go on:
// a refusal is a 403 naming the check, and a decision that could not be made
// is a 503 to retry, whose cause is only logged, both in the plain text twine
// prints. It reports whether the upload may continue.
func (e *Handler) checkGovernance(c *gin.Context, reg registries.Registry, name, version string, up *upload) bool {
	principal := api.PrincipalFrom(c)
	outcome, dec, _ := hosted.Review(c.Request.Context(), e.Governance, hosted.Request{
		Registry: reg, Operation: hosted.OpPublish, Name: name, Version: version,
		Size: up.size, File: up.filename, Digest: up.sha256,
		Actor: principal.Actor(), OrganizationID: principal.OrganizationID,
		Checks: hosted.ChecksFor(reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		e.refuseUpload(c, reg, name, http.StatusForbidden, hosted.RefusalMessage(dec)+". Nothing was uploaded.")
		return false
	case hosted.Unavailable:
		c.Header("Retry-After", pypiUploadRetryAfter)
		e.refuseUpload(c, reg, name, http.StatusServiceUnavailable, "Upload checks are unavailable. Retry shortly. Nothing was uploaded.")
		return false
	}
	return true
}

// checkGuardrail refuses an upload of a name a mirror of the tenant already
// serves (409, a plain-text body naming the mirror and the override needed)
// and audits the warnings of an upload it lets through. It reports whether the
// upload may continue.
func (e *Handler) checkGuardrail(c *gin.Context, reg registries.Registry, name string) bool {
	if e.Guardrail == nil {
		return true
	}
	ctx := c.Request.Context()
	verdict, err := e.Guardrail.CheckName(ctx, api.PrincipalFrom(c).OrganizationID, reg.TenantID, registries.PyPI, name)
	if err != nil {
		slog.ErrorContext(ctx, "pypi upload: public name check failed", "name", name, "registry_id", reg.ID, "err", err)
		e.refuseUpload(c, reg, name, http.StatusInternalServerError, "public name check failed")
		return false
	}
	if verdict.Refused {
		e.refuseUpload(c, reg, name, http.StatusConflict, verdict.Reason+". Nothing was uploaded.")
		return false
	}
	for _, warn := range verdict.Warnings {
		e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=publish message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// recordEverHosted records the uploaded name in the tenant's ever-hosted
// record, which makes the tenant's mirrors refuse it. It runs after the file
// is ready, not inside its transaction: the record is another store, and a
// failed upload must not leave a name behind. Recording is idempotent, so it
// is retried here and repeated by every later upload of the name; if it still
// fails the upload stands (the file is already served) and the failure is
// logged and audited.
func (e *Handler) recordEverHosted(c *gin.Context, reg registries.Registry, name string) {
	if e.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = e.EverHosted.RecordPublish(ctx, reg.TenantID, registries.PyPI, name, reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "pypi upload: recording the name in the ever-hosted record failed", "name", name, "registry_id", reg.ID, "err", err)
	e.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=publish ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}
