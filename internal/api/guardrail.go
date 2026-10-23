package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// ReservationGuardrail is reservations.Guardrail's reservation check: whether
// a pattern may be reserved without shadowing a name the tenant's mirrors
// serve.
type ReservationGuardrail interface {
	CheckReservation(ctx context.Context, organizationID, tenantID string, ecosystem ecosystem.Ecosystem, pattern string) (reservations.Verdict, error)
}

// HostedNameFinder finds a package already hosted under a reservation pattern
// in another hosted registry, among the tenants the scope reaches
// (reservations.HostedNameFinders).
type HostedNameFinder interface {
	FindForPattern(ctx context.Context, scope reservations.NameScope, tenantID string, ecosystem ecosystem.Ecosystem, pattern, excludeRegistryID string) (reservations.HostedName, bool, error)
}

// GuardrailAuditAction is the audit action a guardrail warning is recorded
// under.
func GuardrailAuditAction(kind reservations.WarningKind) string {
	switch kind {
	case reservations.WarnPublicName:
		return audit.ActionGuardrailPublicName
	case reservations.WarnPublicPrefix:
		return audit.ActionGuardrailPublicPrefix
	}
	return audit.ActionGuardrailProbeUnavailable
}

// reservationResult is a created reservation with the guardrail warnings that
// let it through.
type reservationResult struct {
	reservations.Reservation
	Warnings []reservations.Warning `json:"warnings,omitempty"`
} //@name ReservationResult

// recordGuardrailWarnings audits each warning of a reservation that went
// ahead.
func recordGuardrailWarnings(c *gin.Context, deps Deps, reg registries.Registry, warnings []reservations.Warning) {
	for _, w := range warnings {
		recordRegistryAudit(c, deps, GuardrailAuditAction(w.Kind), reg,
			" name="+strconv.Quote(w.Name)+" mirrors="+strconv.Quote(strings.Join(w.MirrorRegistryIDs, ","))+" message="+strconv.Quote(w.Message))
	}
}

type setShadowOverrideRequest struct {
	// Ecosystem is the package ecosystem, for example npm.
	Ecosystem string `json:"ecosystem"`
	// Name is the exact package name to accept shadowing a public package
	// with.
	Name string `json:"name"`
} //@name SetShadowOverrideRequest

func recordOverrideAudit(c *gin.Context, deps Deps, action string, o reservations.Override) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = o.TenantID
	event.Detail = "ecosystem=" + string(o.Ecosystem) + " name=" + strconv.Quote(o.Name)
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// validateOverrideTarget parses an ecosystem and checks it and the name,
// writing a 422 and returning false when they cannot carry an override.
func validateOverrideTarget(c *gin.Context, rawEcosystem, name string) (ecosystem.Ecosystem, bool) {
	eco, ok := ecosystem.Parse(rawEcosystem)
	if !ok || !reservations.ValidPatternEcosystem(eco) {
		validationFailure(c, "ecosystem", "must be one of "+strings.Join(ecosystem.Names(), ", "))
		return "", false
	}
	if _, err := reservations.NameKey(eco, name); err != nil {
		validationFailure(c, "name", "is required and must be a valid package name for the ecosystem (Maven: groupId:artifactId)")
		return "", false
	}
	return eco, true
}

// setShadowOverrideHandler records a per-name guardrail override.
//
// @Summary		Override the public-name guardrail for a name
// @Description	Requires the `registries:admin` permission on `tenant_id` and a license that includes
// @Description	hosted registries. Publishing a name to a hosted registry, or reserving it, is refused
// @Description	with a 409 when one of the tenant's mirrors already serves a public package of that
// @Description	name, because every mirror of the tenant would refuse it from then on. Recording an
// @Description	override for the exact name accepts that: later publishes and reservations of the name
// @Description	are no longer probed. The override stores who set it and when, and is audited.
// @Description	Setting it again keeps the first record.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string						true	"Tenant ID"
// @Param			body		body	setShadowOverrideRequest	true	"Override"
// @Success		200	{object}	reservations.Override
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the license does not include hosted registries"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown ecosystem or invalid name"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/shadow-overrides [put]
func setShadowOverrideHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req setShadowOverrideRequest
		if !BindJSON(c, &req) {
			return
		}
		eco, ok := validateOverrideTarget(c, req.Ecosystem, req.Name)
		if !ok {
			return
		}
		if !requireHostedLicenseFor(c, deps, "recording a guardrail override") {
			return
		}
		o, err := deps.ShadowOverrides.Set(c.Request.Context(), tenantID, eco, req.Name, PrincipalFrom(c).UserID)
		if err != nil {
			WriteInternalError(c, err, "set override")
			return
		}
		recordOverrideAudit(c, deps, audit.ActionShadowOverrideSet, o)
		c.JSON(http.StatusOK, o)
	}
}

// listShadowOverridesHandler lists the tenant's guardrail overrides.
//
// @Summary		List guardrail overrides
// @Description	Requires the `registries:admin` permission on `tenant_id`.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	false	"Only this ecosystem"
// @Success		200	{object}	object{data=[]reservations.Override}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown ecosystem"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/shadow-overrides [get]
func listShadowOverridesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var eco ecosystem.Ecosystem
		if raw := c.Query("ecosystem"); raw != "" {
			parsed, ok := ecosystem.Parse(raw)
			if !ok {
				validationFailure(c, "ecosystem", "must be one of "+strings.Join(ecosystem.Names(), ", "))
				return
			}
			eco = parsed
		}
		list, err := deps.ShadowOverrides.List(c.Request.Context(), tenantID, eco)
		if err != nil {
			WriteInternalError(c, err, "list overrides")
			return
		}
		if list == nil {
			list = []reservations.Override{}
		}
		c.JSON(http.StatusOK, gin.H{"data": list})
	}
}

// removeShadowOverrideHandler clears a guardrail override.
//
// @Summary		Remove a guardrail override
// @Description	Requires the `registries:admin` permission on `tenant_id`. Allowed whatever the license
// @Description	state. The name is probed again at its next publish or reservation; names already
// @Description	published stay published.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name"
// @Success		204
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: there is no override for the name"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown ecosystem or invalid name"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/shadow-overrides [delete]
func removeShadowOverrideHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		name := c.Query("name")
		eco, ok := validateOverrideTarget(c, c.Query("ecosystem"), name)
		if !ok {
			return
		}
		o, err := deps.ShadowOverrides.Remove(c.Request.Context(), tenantID, eco, name)
		if errors.Is(err, reservations.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "there is no override for this name")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "remove override")
			return
		}
		recordOverrideAudit(c, deps, audit.ActionShadowOverrideRemove, o)
		c.Status(http.StatusNoContent)
	}
}
