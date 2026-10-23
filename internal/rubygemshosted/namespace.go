package rubygemshosted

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

// everHostedRetries and everHostedRetryDelay bound how hard a push tries to
// record its name before giving up and leaving it to the next push.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for RubyGems.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// checkReserved applies strict mode: with it on (the default) a gem name no
// reservation of the registry covers is refused with 403, in plain text,
// which `gem push` prints. It reports whether the push may continue.
func (w *writeCall) checkReserved(name string) bool {
	e := w.h
	if e.Reservations == nil {
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(w.c.Request.Context(), e.Reservations, w.reg, name)
	if err != nil {
		slog.ErrorContext(w.c.Request.Context(), "rubygems push: reservation lookup failed", "name", name, "registry_id", w.reg.ID, "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	w.fail(http.StatusForbidden, hosted.OutcomeRefused,
		"no reservation of this registry covers the gem "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve the name on the registry, or turn strict mode off. Nothing was pushed.")
	return false
}

// checkGovernance asks the registry's governance whether the push may go on:
// a refusal is a 403 naming the check, and a decision that could not be made
// is a 503 to retry, whose cause is only logged. It reports whether the push
// may continue.
func (w *writeCall) checkGovernance(name, version string, size int64, digest string) bool {
	outcome, dec, _ := hosted.Review(w.c.Request.Context(), w.h.Governance, hosted.Request{
		Registry: w.reg, Operation: hosted.OpPublish, Name: name, Version: version, Size: size, Digest: digest,
		Actor: w.principal.Actor(), OrganizationID: w.principal.OrganizationID,
		Checks: hosted.ChecksFor(w.reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, hosted.RefusalMessage(dec)+". Nothing was pushed.")
		return false
	case hosted.Unavailable:
		w.c.Header("Retry-After", pushRetryAfter)
		w.fail(http.StatusServiceUnavailable, hosted.OutcomeFailed, "push checks are unavailable; retry shortly. Nothing was pushed.")
		return false
	}
	return true
}

// checkGuardrail refuses a push of a name a mirror of the tenant already
// serves (409, naming the mirror and the override needed) and audits the
// warnings of a push it lets through. It reports whether the push may
// continue.
func (w *writeCall) checkGuardrail(name string) bool {
	e := w.h
	if e.Guardrail == nil {
		return true
	}
	ctx := w.c.Request.Context()
	verdict, err := e.Guardrail.CheckName(withSpelling(ctx, name), w.principal.OrganizationID, w.reg.TenantID, registries.RubyGems, name)
	if err != nil {
		slog.ErrorContext(ctx, "rubygems push: public name check failed", "name", name, "registry_id", w.reg.ID, "err", err)
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "public name check failed")
		return false
	}
	if verdict.Refused {
		w.fail(http.StatusConflict, hosted.OutcomeConflict, verdict.Reason+". Nothing was pushed.")
		return false
	}
	for _, warn := range verdict.Warnings {
		e.report(ctx, w.reg, w.principal, hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=push message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// recordEverHosted records the pushed gem name in the tenant's ever-hosted
// record, which makes the tenant's mirrors refuse it. It runs after the
// version is ready, not inside its claim: the record is another store, and a
// failed push must not leave a name behind. Recording is idempotent, so it is
// retried here and repeated by every later push of the name; if it still fails
// the push stands (the gem is already served) and the failure is logged and
// audited.
func (w *writeCall) recordEverHosted(name string) {
	e := w.h
	if e.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(w.c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = e.EverHosted.RecordPublish(ctx, w.reg.TenantID, registries.RubyGems, name, w.reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "rubygems push: recording the name in the ever-hosted record failed", "name", name, "registry_id", w.reg.ID, "err", err)
	e.report(ctx, w.reg, w.principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=push ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}
