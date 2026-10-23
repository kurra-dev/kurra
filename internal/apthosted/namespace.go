package apthosted

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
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

// everHostedRetries and everHostedRetryDelay bound how hard an upload tries to
// record its name before giving up and leaving it to the next upload.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for apt.
func (h *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return h.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

// AllVersionsPurged implements reservations.PurgeChecker for apt: true when no
// package of that name is stored in any hosted apt registry of the tenant.
func (h *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != registries.Apt {
		return false, nil
	}
	return h.Store.AllVersionsPurged(ctx, tenantID, name)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// bodyETag is the strong entity tag of a small document: the sha256 of its
// bytes.
func bodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func principalActor(p auth.Principal) string {
	return p.Actor()
}

// auditText bounds text the caller supplied before it reaches the audit line.
func auditText(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

// report records ev through the governance seam. An audit failure is logged:
// it cannot undo the write that already happened.
func (h *Handler) report(ctx context.Context, reg registries.Registry, p auth.Principal, ev hosted.Event) {
	if h.Governance == nil {
		return
	}
	ev.Registry = reg
	ev.Actor = principalActor(p)
	ev.OrganizationID = p.OrganizationID
	ev.Name = auditText(ev.Name)
	ev.Version = auditText(ev.Version)
	if err := h.Governance.Report(context.WithoutCancel(ctx), ev); err != nil {
		slog.WarnContext(ctx, "apt hosted audit record failed", "kind", string(ev.Kind), "name", ev.Name, "err", err)
	}
}

// refuseUpload answers a refused upload and audits the refusal.
func (h *Handler) refuseUpload(c *gin.Context, reg registries.Registry, name string, status int, code, message string) {
	api.WriteError(c, status, code, message)
	outcome := hosted.OutcomeRefused
	if status >= http.StatusInternalServerError {
		outcome = hosted.OutcomeFailed
	}
	h.report(c.Request.Context(), reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventRefused, Name: name, Outcome: outcome,
		Detail: "operation=\"publish\" status=" + strconv.Itoa(status) + " reason=" + strconv.Quote(message),
	})
}

// governanceRetryAfter is the Retry-After (seconds) of an upload governance
// could not decide on.
const governanceRetryAfter = "5"

// checkGovernance asks the registry's governance whether the upload may go on:
// a refusal is a 403 naming the check, and a decision that could not be made
// is a 503 to retry, whose cause is only logged. It reports whether the upload
// may continue.
func (h *Handler) checkGovernance(c *gin.Context, reg registries.Registry, name, version string, size int64, digest string) bool {
	principal := api.PrincipalFrom(c)
	outcome, dec, _ := hosted.Review(c.Request.Context(), h.Governance, hosted.Request{
		Registry: reg, Operation: hosted.OpPublish, Name: name, Version: version, Size: size, Digest: digest,
		Actor: principal.Actor(), OrganizationID: principal.OrganizationID,
		Checks: hosted.ChecksFor(reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		h.refuseUpload(c, reg, name, http.StatusForbidden, api.CodeForbidden, hosted.RefusalMessage(dec)+". Nothing was uploaded.")
		return false
	case hosted.Unavailable:
		c.Header("Retry-After", governanceRetryAfter)
		h.refuseUpload(c, reg, name, http.StatusServiceUnavailable, api.CodeInternalError, "upload checks are unavailable; retry shortly. Nothing was uploaded.")
		return false
	}
	return true
}

// checkReserved applies strict mode: with it on (the default) a package name no
// reservation of the registry covers is refused with 403. It reports whether
// the upload may continue.
func (h *Handler) checkReserved(c *gin.Context, reg registries.Registry, name string) bool {
	if h.Reservations == nil {
		h.refuseUpload(c, reg, name, http.StatusInternalServerError, api.CodeInternalError, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(c.Request.Context(), h.Reservations, reg, name)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "apt upload: reservation lookup failed", "name", name, "registry_id", reg.ID, "err", err)
		h.refuseUpload(c, reg, name, http.StatusInternalServerError, api.CodeInternalError, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	h.refuseUpload(c, reg, name, http.StatusForbidden, api.CodeForbidden,
		"no reservation of this registry covers the package name "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve the name on the registry, or turn strict mode off. Nothing was uploaded.")
	return false
}

// checkGuardrail refuses an upload of a name a mirror of the tenant already
// lists (409, naming the mirror and the override needed) and audits the
// warnings of an upload it lets through. It reports whether the upload may
// continue.
func (h *Handler) checkGuardrail(c *gin.Context, reg registries.Registry, name string) bool {
	if h.Guardrail == nil {
		return true
	}
	ctx := c.Request.Context()
	verdict, err := h.Guardrail.CheckName(ctx, api.PrincipalFrom(c).OrganizationID, reg.TenantID, registries.Apt, name)
	if err != nil {
		slog.ErrorContext(ctx, "apt upload: public name check failed", "name", name, "registry_id", reg.ID, "err", err)
		h.refuseUpload(c, reg, name, http.StatusInternalServerError, api.CodeInternalError, "public name check failed")
		return false
	}
	if verdict.Refused {
		h.refuseUpload(c, reg, name, http.StatusConflict, api.CodeConflict, verdict.Reason+". Nothing was uploaded.")
		return false
	}
	for _, warn := range verdict.Warnings {
		h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=publish message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// recordEverHosted records the uploaded package name in the tenant's
// ever-hosted record. It runs after the package is stored, not inside the
// listing: the record is another store, and a failed upload must not leave a
// name behind. Recording is idempotent, so it is retried here and repeated by
// every later upload of the name; if it still fails the upload stands (the
// package is already served) and the failure is audited.
func (h *Handler) recordEverHosted(c *gin.Context, reg registries.Registry, name string) {
	if h.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = h.EverHosted.RecordPublish(ctx, reg.TenantID, registries.Apt, name, reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "apt upload: recording the name in the ever-hosted record failed", "name", name, "registry_id", reg.ID, "err", err)
	h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=publish ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}
