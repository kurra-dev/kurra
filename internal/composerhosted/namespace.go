package composerhosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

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

// everHostedRetries and everHostedRetryDelay bound how hard an upload tries to
// record its package name before giving up and leaving it to the next upload.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for Composer. A
// reservation is a vendor, so the globs are matched against the vendor.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// checkReserved applies strict mode: with it on (the default) a package whose
// vendor no reservation of the registry covers is refused with 403, in the
// admin API's error envelope. It reports whether the upload may continue.
func (u *uploadCall) checkReserved(name string) bool {
	e := u.h
	if e.Reservations == nil {
		u.refuse(http.StatusInternalServerError, api.CodeInternalError, hosted.OutcomeFailed, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(u.c.Request.Context(), e.Reservations, u.reg, name)
	if err != nil {
		slog.ErrorContext(u.c.Request.Context(), "composer upload: reservation lookup failed", "package", name, "registry_id", u.reg.ID, "err", err)
		u.refuse(http.StatusInternalServerError, api.CodeInternalError, hosted.OutcomeFailed, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	vendor, _, _ := strings.Cut(name, "/")
	u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused,
		"no reservation of this registry covers the vendor "+strconv.Quote(vendor)+" of the package "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve the vendor on the registry, or turn strict mode off. Nothing was uploaded.")
	return false
}

// checkGovernance asks the registry's governance whether the upload may go
// on: a refusal is a 403 naming the check, and a decision that could not be
// made is a 503 to retry, whose cause is only logged. It reports whether the
// upload may continue.
func (u *uploadCall) checkGovernance(name, version string, size int64, digest string) bool {
	outcome, dec, _ := hosted.Review(u.c.Request.Context(), u.h.Governance, hosted.Request{
		Registry: u.reg, Operation: hosted.OpPublish, Name: name, Version: version, Size: size, Digest: digest,
		Actor: u.principal.Actor(), OrganizationID: u.principal.OrganizationID,
		Checks: hosted.ChecksFor(u.reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		u.refuse(http.StatusForbidden, api.CodeForbidden, hosted.OutcomeRefused, hosted.RefusalMessage(dec)+". Nothing was uploaded.")
		return false
	case hosted.Unavailable:
		u.c.Header("Retry-After", uploadRetryAfter)
		u.refuse(http.StatusServiceUnavailable, api.CodeInternalError, hosted.OutcomeFailed, "upload checks are unavailable; retry shortly. Nothing was uploaded.")
		return false
	}
	return true
}

// checkGuardrail refuses an upload of a package name a mirror of the tenant
// already serves (409, naming the mirror and the override needed) and audits
// the warnings of an upload it lets through. It reports whether the upload may
// continue.
func (u *uploadCall) checkGuardrail(name string) bool {
	e := u.h
	if e.Guardrail == nil {
		return true
	}
	ctx := u.c.Request.Context()
	verdict, err := e.Guardrail.CheckName(ctx, u.principal.OrganizationID, u.reg.TenantID, registries.Composer, name)
	if err != nil {
		slog.ErrorContext(ctx, "composer upload: public name check failed", "package", name, "registry_id", u.reg.ID, "err", err)
		u.refuse(http.StatusInternalServerError, api.CodeInternalError, hosted.OutcomeFailed, "public name check failed")
		return false
	}
	if verdict.Refused {
		u.conflict(verdict.Reason + ". Nothing was uploaded.")
		return false
	}
	for _, warn := range verdict.Warnings {
		e.report(ctx, u.reg, u.principal, hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=upload message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// recordEverHosted records the uploaded package name in the tenant's
// ever-hosted record, which makes the tenant's mirrors refuse it. It runs
// after the version is ready, not inside its claim: the record is another
// store, and a failed upload must not leave a name behind. Recording is
// idempotent, so it is retried here and repeated by every later upload of the
// name; if it still fails the upload stands (the package is already served)
// and the failure is logged and audited.
func (u *uploadCall) recordEverHosted(name string) {
	e := u.h
	if e.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(u.c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = e.EverHosted.RecordPublish(ctx, u.reg.TenantID, registries.Composer, name, u.reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "composer upload: recording the name in the ever-hosted record failed", "package", name, "registry_id", u.reg.ID, "err", err)
	e.report(ctx, u.reg, u.principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=upload ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}
