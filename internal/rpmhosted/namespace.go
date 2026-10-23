package rpmhosted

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
	"github.com/kurra-dev/kurra/internal/rpmpackage"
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

// maxCapabilityWarnings bounds how many reserved-capability matches one upload
// reports and audits.
const maxCapabilityWarnings = 20

// FindHostedName implements reservations.HostedNameFinder for RPM.
func (h *Handler) FindHostedName(ctx context.Context, scope reservations.NameScope, tenantID string, globs []string, excludeRegistryID string) (reservations.HostedName, bool, error) {
	return h.Store.FindHostedName(ctx, scope, tenantID, globs, excludeRegistryID)
}

var (
	_ reservations.PurgeChecker     = (*Handler)(nil)
	_ reservations.HostedNameFinder = (*Handler)(nil)
)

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
		c.Header("Retry-After", uploadRetryAfter)
		h.refuseUpload(c, reg, name, http.StatusServiceUnavailable, api.CodeInternalError, "upload checks are unavailable; retry shortly. Nothing was uploaded.")
		return false
	}
	return true
}

// checkReserved applies strict mode: with it on (the default) a package name
// no reservation of the registry covers is refused with 403. It reports
// whether the upload may continue.
func (h *Handler) checkReserved(c *gin.Context, reg registries.Registry, name string) bool {
	if h.Reservations == nil {
		h.refuseUpload(c, reg, name, http.StatusInternalServerError, api.CodeInternalError, "reservations are not configured")
		return false
	}
	dec, err := reservations.CheckPublish(c.Request.Context(), h.Reservations, reg, name)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "rpm upload: reservation lookup failed", "name", name, "registry_id", reg.ID, "err", err)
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
	verdict, err := h.Guardrail.CheckName(ctx, api.PrincipalFrom(c).OrganizationID, reg.TenantID, registries.RPM, name)
	if err != nil {
		slog.ErrorContext(ctx, "rpm upload: public name check failed", "name", name, "registry_id", reg.ID, "err", err)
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
// ever-hosted record, which makes the tenant's mirrors refuse it. It runs
// after the package is ready, not inside its claim: the record is another
// store, and a failed upload must not leave a name behind. Recording is
// idempotent, so it is retried here and repeated by every later upload of the
// name; if it still fails the upload stands (the package is already served)
// and the failure is logged and audited.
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
		if _, err = h.EverHosted.RecordPublish(ctx, reg.TenantID, registries.RPM, name, reg.ID); err == nil {
			return
		}
		if errors.Is(err, reservations.ErrNotFound) || errors.Is(err, reservations.ErrInvalidName) {
			break
		}
	}
	slog.ErrorContext(ctx, "rpm upload: recording the name in the ever-hosted record failed", "name", name, "registry_id", reg.ID, "err", err)
	h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
		Kind: hosted.EventChange, Action: audit.ActionEverHostedRecordFailed, Name: name,
		Outcome: hosted.OutcomeFailed, Detail: "operation=publish ever_hosted=unrecorded err=" + strconv.Quote(err.Error()),
	})
}

// reservedCapability is a name a package provides or obsoletes that another
// hosted registry of the organisation reserves.
type reservedCapability struct {
	relation   string // "provides" or "obsoletes"
	capability string
	pattern    string
	// registry is the slug of the registry holding the reservation, empty when
	// it is an organization-wide reservation of another tenant, which is not
	// disclosed.
	registry string
}

func (r reservedCapability) message(nevra string) string {
	verb := "provided"
	if r.relation == "obsoletes" {
		verb = "obsoleted"
	}
	lead := r.capability + " " + verb + " by " + nevra + " matches "
	if r.registry == "" {
		return lead + "an organization-wide reservation"
	}
	return lead + "reservation " + r.pattern + " of registry " + r.registry
}

func (r reservedCapability) body(nevra string) gin.H {
	out := gin.H{"kind": "reserved_capability", "relation": r.relation, "capability": r.capability, "message": r.message(nevra)}
	if r.registry != "" {
		out["registry"], out["reservation"] = r.registry, r.pattern
	}
	return out
}

// reservedCapabilities returns the names p provides or obsoletes that a
// reservation of another hosted registry of the organisation covers. A
// failure to look is logged and reports nothing: it never refuses the upload.
func (h *Handler) reservedCapabilities(ctx context.Context, regs RegistryLookup, reg registries.Registry, p rpmpackage.Package) []reservedCapability {
	if h.Reservations == nil {
		return nil
	}
	all, err := h.Reservations.ListForOrgOf(ctx, reg.TenantID, registries.RPM)
	if err != nil {
		slog.WarnContext(ctx, "rpm upload: listing the organization's reservations failed", "registry_id", reg.ID, "err", err)
		return nil
	}
	var others []reservations.Reservation
	for _, r := range all {
		if r.RegistryID != reg.ID {
			others = append(others, r)
		}
	}
	if len(others) == 0 {
		return nil
	}
	slugs := map[string]string{}
	slugOf := func(r reservations.Reservation) string {
		if r.TenantID != reg.TenantID {
			return ""
		}
		if slug, ok := slugs[r.RegistryID]; ok {
			return slug
		}
		other, err := regs.GetAny(ctx, r.TenantID, r.RegistryID)
		if err != nil {
			slog.WarnContext(ctx, "rpm upload: looking up a reserving registry failed", "registry_id", r.RegistryID, "err", err)
		}
		slugs[r.RegistryID] = other.Slug
		return other.Slug
	}

	var out []reservedCapability
	seen := map[string]bool{}
	scan := func(relation string, deps []rpmpackage.Dependency) {
		for _, d := range deps {
			for _, r := range others {
				key := relation + "\x00" + d.Name + "\x00" + r.ID
				if len(out) >= maxCapabilityWarnings || seen[key] || !reservations.Covers(registries.RPM, r.NormalizedPattern, d.Name) {
					continue
				}
				seen[key] = true
				out = append(out, reservedCapability{relation: relation, capability: d.Name, pattern: r.NormalizedPattern, registry: slugOf(r)})
			}
		}
	}
	scan("provides", p.Provides)
	scan("obsoletes", p.Obsoletes)
	return out
}

// warnReservedCapabilities audits what reservedCapabilities found, and returns
// the warnings the upload's response carries. The upload goes ahead: the
// reservation protects the names of packages, and the tenant's mirrors still
// refuse a package that provides or obsoletes a reserved name.
func (h *Handler) warnReservedCapabilities(c *gin.Context, regs RegistryLookup, reg registries.Registry, p rpmpackage.Package) []gin.H {
	ctx := c.Request.Context()
	found := h.reservedCapabilities(ctx, regs, reg, p)
	if len(found) == 0 {
		return nil
	}
	nevra := p.FileName()
	nevra = strings.TrimSuffix(nevra, ".rpm")
	warnings := make([]gin.H, 0, len(found))
	for _, f := range found {
		warnings = append(warnings, f.body(nevra))
		h.report(ctx, reg, api.PrincipalFrom(c), hosted.Event{
			Kind: hosted.EventChange, Action: audit.ActionHostedReservedCapability, Name: p.Name, Version: versionLabel(p), Outcome: hosted.OutcomeSuccess,
			Detail: "operation=publish relation=" + f.relation + " capability=" + strconv.Quote(f.capability) + " reservation=" + strconv.Quote(f.pattern) +
				" registry=" + strconv.Quote(f.registry),
		})
	}
	return warnings
}
