package ocihosted

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociwire"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// EverHostedRecorder is the ever-hosted record's write side
// (*reservations.Denier, which also drops its cached deny decisions).
type EverHostedRecorder interface {
	RecordPublish(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, error)
}

// everHostedRetries and everHostedRetryDelay bound how hard a manifest push
// tries to record its repository before leaving it to the next push.
var (
	everHostedRetries    = 3
	everHostedRetryDelay = 100 * time.Millisecond
)

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

// FindHostedName implements reservations.HostedNameFinder: it looks for a
// repository the globs match in another hosted Docker registry of the
// organization.
func (h *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	if h.Names == nil {
		return reservations.HostedName{}, false, nil
	}
	return h.Names.FindHostedRepo(ctx, scope, tenantID, globs, excludeRegistryID)
}

// AllVersionsPurged implements reservations.PurgeChecker: true when no hosted
// Docker registry of the tenant holds a manifest of the repository any more.
// Without a name store nothing is known, and releasing the name needs the
// explicit confirmation.
func (h *Handler) AllVersionsPurged(ctx context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	if ecosystem != h.ecosystem() || h.Names == nil {
		return false, nil
	}
	return h.Names.RepoPurged(ctx, tenantID, name)
}

// ReservationAllowed reports whether strict mode lets reg take a write to the
// repository: always when strict mode is off or a reservation of reg covers
// the repository's name. It is for callers that write to the registry by other
// means than the wire protocol.
func (h *Handler) ReservationAllowed(ctx context.Context, reg registries.Registry, repo string) (bool, error) {
	if h.Reservations == nil {
		return false, errors.New("ocihosted: reservations are not configured")
	}
	dec, err := reservations.CheckPublish(ctx, h.Reservations, reg, h.nameOf(repo))
	return dec.Allowed, err
}

// RecordEverHosted records the name of a repository in the ever-hosted record
// after a publish by other means than the wire protocol.
func (h *Handler) RecordEverHosted(ctx context.Context, reg registries.Registry, principal auth.Principal, repo string) {
	h.recordEverHosted(ctx, reg, principal, h.nameOf(repo))
}

// Report records an event through the governance seam.
func (h *Handler) Report(ctx context.Context, reg registries.Registry, principal auth.Principal, ev hosted.Event) {
	h.report(ctx, reg, principal, ev)
}

// checkReserved applies strict mode to a write to the repository the request
// addresses: with it on (the default), a repository no reservation of the
// registry covers is refused with the registry protocol's DENIED error, whose
// message docker prints after "error from registry:". A reservation is a repository-name
// prefix on path-segment boundaries. It reports whether the write may go on.
// A name the engine would reject is left to it.
func (h *Handler) checkReserved(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target) bool {
	if target.Name == "" || !ociregistry.ValidName(target.Name) {
		return true
	}
	if h.Reservations == nil {
		h.refuse(c, reg, principal, target, http.StatusInternalServerError, hosted.OutcomeFailed, "reservations are not configured")
		return false
	}
	name := h.nameOf(target.Name)
	dec, err := reservations.CheckPublish(c.Request.Context(), h.Reservations, reg, name)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "oci push: reservation lookup failed", "name", name, "registry_id", reg.ID, "err", err)
		h.refuse(c, reg, principal, target, http.StatusInternalServerError, hosted.OutcomeFailed, "reservation lookup failed")
		return false
	}
	if dec.Allowed {
		return true
	}
	h.refuse(c, reg, principal, target, http.StatusForbidden, hosted.OutcomeRefused,
		"no reservation of this registry covers the "+h.noun()+" "+strconv.Quote(name)+", and the registry is in strict mode: "+
			"a user with the "+string(rbac.PermissionRegistriesAdmin)+" permission must reserve a prefix of the "+h.noun()+" name on the registry, or turn strict mode off. Nothing was pushed.")
	return false
}

// governanceRetryAfter is the Retry-After (seconds) of a push governance could
// not decide on.
const governanceRetryAfter = "5"

// checkGovernance asks the registry's governance whether the manifest push may
// go on: a refusal is a 403 DENIED naming the check, and a decision that could
// not be made is a 503 UNAVAILABLE to retry, whose cause is only logged. The
// blobs the manifest references were already uploaded, so the content size is
// unknown; the digest is known only for a push by digest, and the version is
// the tag or digest pushed. A name the engine would reject is left to it. It
// reports whether the push may continue.
func (h *Handler) checkGovernance(c *gin.Context, reg registries.Registry, principal auth.Principal, target ociwire.Target) bool {
	if target.Name == "" || !ociregistry.ValidName(target.Name) {
		return true
	}
	digest, _ := strings.CutPrefix(target.Ref, "sha256:")
	if digest == target.Ref {
		digest = ""
	}
	outcome, dec, _ := hosted.Review(c.Request.Context(), h.Governance, hosted.Request{
		Registry: reg, Operation: hosted.OpPublish, Name: target.Name, Version: target.Ref, Digest: digest,
		Actor: actor(principal), OrganizationID: principal.OrganizationID,
		Checks: hosted.ChecksFor(reg, hosted.OpPublish),
	})
	switch outcome {
	case hosted.Refused:
		h.refuse(c, reg, principal, target, http.StatusForbidden, hosted.OutcomeRefused, hosted.RefusalMessage(dec)+". Nothing was pushed.")
		return false
	case hosted.Unavailable:
		h.refuse(c, reg, principal, target, http.StatusServiceUnavailable, hosted.OutcomeFailed, "push checks are unavailable; retry shortly. Nothing was pushed.")
		return false
	}
	return true
}

// recordEverHosted records the repository of a pushed manifest in the
// tenant's ever-hosted record. It runs after the manifest is stored, not
// inside the push: the record is another store, and a failed push must not
// leave a name behind. Recording is idempotent, so it is retried here and
// repeated by every later manifest push to the repository; if it still fails
// the push stands and the failure is logged and audited. The record does not
// make the tenant's Docker mirrors refuse the name, because an image
// reference carries the registry's own host; only reservations do.
func (h *Handler) recordEverHosted(ctx context.Context, reg registries.Registry, principal auth.Principal, repo string) {
	if h.EverHosted == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var err error
	for attempt := range everHostedRetries {
		if attempt > 0 {
			time.Sleep(everHostedRetryDelay)
		}
		if _, err = h.EverHosted.RecordPublish(ctx, reg.TenantID, h.ecosystem(), repo, reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "oci push: recording the repository in the ever-hosted record failed", "name", repo, "registry_id", reg.ID, "err", err)
	h.report(ctx, reg, principal, hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: auditText(repo),
		Outcome: hosted.OutcomeFailed, Detail: "operation=" + strconv.Quote("PUT manifest") + " ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}
