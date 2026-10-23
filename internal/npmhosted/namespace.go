package npmhosted

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func quote(s string) string { return strconv.Quote(s) }

// everHostedRetries and everHostedRetryDelay bound how hard a publish tries
// to record its name before giving up and leaving it to the next publish.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// checkReserved applies strict mode: with it on (the default) a name no
// reservation of the registry covers is refused with 403 and a JSON error the
// npm client prints. It reports whether the publish may continue.
func (w *writeCall) checkReserved() bool {
	if w.h.Reservations == nil {
		w.fail(http.StatusInternalServerError, hosted.OutcomeFailed, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(w.c.Request.Context(), w.h.Reservations, w.reg, w.name)
	if err != nil {
		w.internalError("reservation lookup", err)
		return false
	}
	if dec.Allowed {
		return true
	}
	w.failWith(http.StatusForbidden, hosted.OutcomeRefused, gin.H{
		"error": fmt.Sprintf("no reservation of this registry covers %q, and the registry is in strict mode: "+
			"a user with the %s permission must reserve the name (or its scope) on the registry, or turn strict mode off; nothing was published", w.name, rbac.PermissionRegistriesAdmin),
		"code": api.CodeForbidden,
	})
	return false
}

// governanceRetryAfter is the Retry-After (seconds) of a publish governance
// could not decide on.
const governanceRetryAfter = "5"

// checkGovernance asks the registry's governance whether the publish may go
// on: a refusal is a 403 naming the check, and a decision that could not be
// made is a 503 to retry, whose cause is only logged. It reports whether the
// publish may continue.
func (w *writeCall) checkGovernance(name, version string, size int64, digest string) bool {
	outcome, dec, _ := hosted.Review(w.c.Request.Context(), w.h.Governance, hosted.Request{
		Registry: w.reg, Operation: hosted.OpPublish, Name: name, Version: version, Size: size, Digest: digest,
		Actor: w.actor(), OrganizationID: w.principal.OrganizationID,
		Checks: hosted.ChecksFor(w.reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		w.fail(http.StatusForbidden, hosted.OutcomeRefused, hosted.RefusalMessage(dec)+"; nothing was published")
		return false
	case hosted.Unavailable:
		w.c.Header("Retry-After", governanceRetryAfter)
		w.fail(http.StatusServiceUnavailable, hosted.OutcomeFailed, "publish checks are unavailable; retry shortly; nothing was published")
		return false
	}
	return true
}

// checkGuardrail refuses a publish of a name a mirror of the tenant already
// serves (409, JSON error naming the mirror and the override needed) and
// audits the warnings of a publish it lets through. It reports whether the
// publish may continue.
func (w *writeCall) checkGuardrail() (warnings []reservations.Warning, ok bool) {
	if w.h.Guardrail == nil {
		return nil, true
	}
	ctx := w.c.Request.Context()
	verdict, err := w.h.Guardrail.CheckName(ctx, w.principal.OrganizationID, w.reg.TenantID, registries.NPM, w.name)
	if err != nil {
		w.internalError("public name check", err)
		return nil, false
	}
	if verdict.Refused {
		w.failWith(http.StatusConflict, hosted.OutcomeConflict, gin.H{"error": verdict.Reason, "code": api.CodeConflict})
		return nil, false
	}
	for _, warn := range verdict.Warnings {
		w.h.reportEvent(ctx, w.reg, w.principal, hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: w.name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=publish message=" + quote(warn.Message) + " mirrors=" + quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		}, "guardrail warning")
	}
	return verdict.Warnings, true
}

// recordEverHosted records the published name in the tenant's ever-hosted
// record, which makes the tenant's mirrors refuse it. It runs after the
// version is ready, not inside its transaction: the record is another store,
// and a failed publish must not leave a name behind. Recording is idempotent,
// so it is retried here and repeated by every later publish of the name; if
// it still fails the publish stands (the version is already served) and the
// failure is logged and audited.
func (w *writeCall) recordEverHosted() {
	if w.h.EverHosted == nil {
		return
	}
	ctx := context.WithoutCancel(w.c.Request.Context())
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = w.h.EverHosted.RecordPublish(ctx, w.reg.TenantID, registries.NPM, w.name, w.reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "npm publish: recording the name in the ever-hosted record failed", "name", w.name, "registry_id", w.reg.ID, "err", err)
	w.report(hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Version: w.version,
		Outcome: hosted.OutcomeFailed, Detail: "operation=publish ever_hosted=unrecorded err=" + quote(err.Error()),
	})
}
