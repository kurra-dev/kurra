package mavenhosted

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
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// EverHostedRecorder is the ever-hosted record's write side
// (*reservations.Denier, which also drops its cached deny decisions).
type EverHostedRecorder interface {
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error)
}

// everHostedRetries and everHostedRetryDelay bound how hard a deploy tries to
// record its artifact before giving up and leaving it to the next deploy.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

// FindHostedName implements reservations.HostedNameFinder for Maven.
func (e *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return e.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// checkReserved applies strict mode: with it on (the default) a groupId (or
// groupId:artifactId) that no reservation of the registry covers is refused
// with 403, in plain text. A reservation is a groupId prefix, so an artifact is
// covered by the reservation of its group. It reports whether the deploy may
// continue.
func (e *Handler) checkReserved(c *gin.Context, reg registries.Registry, name string) bool {
	if e.Reservations == nil {
		c.String(http.StatusInternalServerError, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(c.Request.Context(), e.Reservations, reg, name)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "maven deploy: reservation lookup failed", "name", name, "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	group, _, _ := strings.Cut(name, ":")
	c.String(http.StatusForbidden,
		"no reservation of this registry covers the groupId "+strconv.Quote(group)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve a groupId prefix that covers it on the registry, or turn strict mode off. Nothing was deployed.")
	return false
}

// checkGovernance asks the registry's governance whether the content file may
// be deployed: a refusal is a 403 naming the check, and a decision that could
// not be made is a 503 to retry, whose cause is only logged. It only writes
// the response: the deferred auditWrites records every response of 400 or
// above, so reporting here too would audit it twice. It reports whether the
// deploy may continue.
func (e *Handler) checkGovernance(c *gin.Context, reg registries.Registry, p mavenpackage.Path, sp *spooled) bool {
	principal := api.PrincipalFrom(c)
	name, version := coordinates(p)
	outcome, dec, _ := hosted.Review(c.Request.Context(), e.Governance, hosted.Request{
		Registry: reg, Operation: hosted.OpPublish, Name: name, Version: version,
		Size: sp.size, File: p.FilePath, Digest: sp.sha256,
		Actor: principal.Actor(), OrganizationID: principal.OrganizationID,
		Checks: hosted.ChecksFor(reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		c.String(http.StatusForbidden, "%s. Nothing was deployed.", hosted.RefusalMessage(dec))
		return false
	case hosted.Unavailable:
		c.Header("Retry-After", retryAfter)
		c.String(http.StatusServiceUnavailable, "deploy checks are unavailable; retry shortly. Nothing was deployed.")
		return false
	}
	return true
}

// checkGuardrail refuses a deploy of a groupId:artifactId a mirror of the
// tenant already serves (409, naming the mirror and the override needed) and
// audits the warnings of a deploy it lets through. An artifact the registry
// already holds passed this check with its first file, so only the first file
// of a new artifact asks the mirrors. It reports whether the deploy may
// continue.
func (e *Handler) checkGuardrail(c *gin.Context, reg registries.Registry, groupID, artifactID string) bool {
	if e.Guardrail == nil {
		return true
	}
	ctx := c.Request.Context()
	if _, err := e.Store.GetPackage(ctx, reg.TenantID, reg.ID, groupID, artifactID); err == nil {
		return true
	} else if !errors.Is(err, mavenpackage.ErrNotFound) {
		e.storageFailed(c, "package "+groupID+":"+artifactID, err)
		return false
	}
	principal := api.PrincipalFrom(c)
	name := groupID + ":" + artifactID
	verdict, err := e.Guardrail.CheckName(ctx, principal.OrganizationID, reg.TenantID, registries.Maven, name)
	if err != nil {
		slog.ErrorContext(ctx, "maven deploy: public name check failed", "name", name, "registry_id", reg.ID, "err", err)
		c.String(http.StatusInternalServerError, "public name check failed")
		return false
	}
	if verdict.Refused {
		c.String(http.StatusConflict, verdict.Reason+". Nothing was deployed.")
		return false
	}
	for _, warn := range verdict.Warnings {
		e.report(ctx, reg, principal, hosted.Event{
			Kind: hosted.EventChange, Action: api.GuardrailAuditAction(warn.Kind), Name: name, Outcome: hosted.OutcomeSuccess,
			Detail: "operation=deploy message=" + strconv.Quote(warn.Message) + " mirrors=" + strconv.Quote(strings.Join(warn.MirrorRegistryIDs, ",")),
		})
	}
	return true
}

// recordEverHosted records the artifact in the tenant's ever-hosted record,
// which makes the tenant's mirrors refuse it. It runs once a version is
// available to readers, not inside a file's claim: the record is another
// store, and a failed deploy must not leave a name behind. Recording is
// idempotent, so it is retried here and repeated by every later deploy of an
// available version; if it still fails the deploy stands (the version is
// already served) and the failure is logged and audited.
func (e *Handler) recordEverHosted(ctx context.Context, reg registries.Registry, principal auth.Principal, name string) {
	if e.EverHosted == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = e.EverHosted.RecordPublish(ctx, reg.TenantID, registries.Maven, name, reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "maven deploy: recording the artifact in the ever-hosted record failed", "name", name, "registry_id", reg.ID, "err", err)
	e.report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=deploy ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}

// healEverHosted records the artifact of a version that is already available
// when a deploy finds one of its files stored. A re-run of a deploy whose
// recording failed therefore repairs it.
func (e *Handler) healEverHosted(ctx context.Context, reg registries.Registry, principal auth.Principal, p mavenpackage.Path) {
	if e.EverHosted == nil {
		return
	}
	v, err := e.Store.GetVersion(ctx, reg.TenantID, reg.ID, p.GroupID, p.ArtifactID, p.Version)
	if err != nil || v.State != mavenpackage.StateReady {
		return
	}
	e.recordEverHosted(ctx, reg, principal, p.GroupID+":"+p.ArtifactID)
}
