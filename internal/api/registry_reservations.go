package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

type addReservationRequest struct {
	// Pattern is what to reserve, in the registry's ecosystem's unit: an
	// npm scope (@acme), a Maven groupId prefix (com.acme), a NuGet id
	// prefix, a Composer vendor, a Terraform namespace, a Go module-path
	// prefix, an OCI repository-name prefix, a Helm chart-name prefix, or a
	// name or glob (acme-*) for apt, rpm, PyPI, Cargo and RubyGems.
	Pattern string `json:"pattern"`
	// ShadowPublicOverride records the guardrail override for an exact
	// name along with the reservation: the name is not probed against the
	// tenant's mirrors, and later publishes of it are not either.
	ShadowPublicOverride bool `json:"shadow_public_override,omitempty"`
} //@name AddReservationRequest

// writeReservationError maps the reservation store's errors to the admin
// API's shared error shapes. A conflict names the other reservation only
// when it belongs to the caller's own tenant; any other can only be an
// organization-wide one, reported without identifying it.
func writeReservationError(c *gin.Context, tenantID string, err error, what string) {
	var conflict *reservations.ConflictError
	switch {
	case errors.As(err, &conflict):
		if conflict.With.TenantID == tenantID {
			WriteError(c, http.StatusConflict, CodeConflict,
				"pattern overlaps reservation "+conflict.With.ID+" ("+strconv.Quote(conflict.With.Pattern)+") of registry "+conflict.With.RegistryID,
				FieldError{Field: "pattern", Message: "overlaps reservation " + conflict.With.ID})
			return
		}
		WriteError(c, http.StatusConflict, CodeConflict,
			"pattern overlaps an organization-wide reservation",
			FieldError{Field: "pattern", Message: "overlaps an existing reservation in your organization"})
	case errors.Is(err, reservations.ErrOverlap):
		WriteError(c, http.StatusConflict, CodeConflict, "pattern overlaps an existing reservation in your organization")
	case errors.Is(err, reservations.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, reservations.ErrNotHosted):
		validationFailure(c, "registry_id", "reservations apply to hosted registries only")
	case errors.Is(err, reservations.ErrRegistryInactive):
		WriteError(c, http.StatusConflict, CodeConflict, "registry is removed; restore it before adding reservations")
	case errors.Is(err, reservations.ErrInvalidPattern):
		validationFailure(c, "pattern", strings.TrimPrefix(err.Error(), reservations.ErrInvalidPattern.Error()+": "))
	default:
		WriteInternalError(c, err, what)
	}
}

// invalidateDeny drops cached mirror deny decisions for the ecosystem in
// every tenant: reservations apply across the whole organization.
func invalidateDeny(deps Deps, ecosystem string) {
	if deps.DenyInvalidator != nil {
		deps.DenyInvalidator.Invalidate("", ecosystem)
	}
}

func recordReservationAudit(c *gin.Context, deps Deps, action string, reg registries.Registry, r reservations.Reservation) {
	recordRegistryAudit(c, deps, action, reg,
		" reservation_id="+r.ID+" pattern="+strconv.Quote(r.NormalizedPattern))
}

// addReservationHandler reserves a name pattern on a hosted registry.
//
// @Summary		Reserve a name on a hosted registry
// @Description	Requires the `registries:admin` permission on `tenant_id` and a license that includes
// @Description	hosted registries. A reservation made by a caller holding `org_settings:write` is
// @Description	organization-wide: every mirror of every tenant of the organization refuses what it
// @Description	covers. Anyone else's is `tenant_only`: it binds only this tenant's mirrors and is
// @Description	ignored by the other tenants. A pattern that overlaps another reservation of the same
// @Description	ecosystem binding this tenant, organization-wide or this tenant's own, is a 409 (for
// @Description	example `@acme` and `@acme/foo`, or `com.acme` and
// @Description	`com.acme.billing`, but not `com.acme` and `com.acmecorp`). The 409 names the
// @Description	conflicting reservation only when it belongs to this tenant. Only hosted registries
// @Description	have reservations. A pattern that covers a package another hosted registry of this
// @Description	tenant already holds is a 409 as well. For an organization-wide reservation the check
// @Description	also covers the other tenants of the organization, and that 409 does not say which
// @Description	tenant, registry or package. A reservation of one exact name is
// @Description	checked against the public names the tenant's mirrors serve: when a mirror's upstream has
// @Description	the name the request is a 409 naming the mirror, unless `shadow_public_override` is true
// @Description	(which records the override). A scope, a vendor or namespace, or a glob only produces a
// @Description	`warnings` entry in the 201 body, as does a name whose upstreams could not be asked.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			registry_id	path	string					true	"Registry ID"
// @Param			body		body	addReservationRequest	true	"Reservation"
// @Success		201	{object}	reservationResult
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the license does not include hosted registries"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: overlaps an existing reservation, covers a package hosted in another registry, is a name a mirror already serves, or the registry is removed"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid pattern, shadow_public_override on a pattern that is not one exact name, or the registry is not hosted"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/reservations [post]
func addReservationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req addReservationRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		if reg.Kind != registries.KindHosted {
			validationFailure(c, "registry_id", "reservations apply to hosted registries only")
			return
		}
		if err := reservations.ValidatePattern(reg.Ecosystem, req.Pattern); err != nil {
			writeReservationError(c, tenantID, err, "validate reservation")
			return
		}
		if !requireHostedLicense(c, deps) {
			return
		}
		normalized, _ := reservations.NormalizePattern(reg.Ecosystem, req.Pattern)
		if req.ShadowPublicOverride && !reservations.IsExactName(reg.Ecosystem, normalized) {
			validationFailure(c, "shadow_public_override", "applies to a reservation of one exact package name")
			return
		}
		// Every mirror of the organization refuses what an organization-wide
		// reservation covers, so only someone who sets the organization's
		// policy makes one; anyone else's binds only this tenant's mirrors.
		principal := PrincipalFrom(c)
		orgWide := principal.OrganizationID != "" && HasPermission(principal, rbac.PermissionOrgSettingsWrite)
		if !checkHostedElsewhere(c, deps, tenantID, reg, normalized, orgWide) {
			return
		}
		var warnings []reservations.Warning
		if !req.ShadowPublicOverride && deps.Guardrail != nil {
			verdict, err := deps.Guardrail.CheckReservation(ctx, PrincipalFrom(c).OrganizationID, tenantID, reg.Ecosystem, normalized)
			if err != nil {
				WriteInternalError(c, err, "check public names")
				return
			}
			if verdict.Refused {
				WriteError(c, http.StatusConflict, CodeConflict, verdict.Reason, FieldError{Field: "pattern", Message: "a mirror already serves this name"})
				return
			}
			warnings = verdict.Warnings
		}
		add := deps.Reservations.AddForTenant
		if orgWide {
			add = deps.Reservations.Add
		}
		r, err := add(ctx, tenantID, reg.ID, req.Pattern, principal.UserID)
		if err != nil {
			writeReservationError(c, tenantID, err, "add reservation")
			return
		}
		invalidateDeny(deps, reg.Ecosystem)
		recordReservationAudit(c, deps, audit.ActionReservationAdd, reg, r)
		if req.ShadowPublicOverride && deps.ShadowOverrides != nil {
			o, err := deps.ShadowOverrides.Set(ctx, tenantID, reg.Ecosystem, r.NormalizedPattern, PrincipalFrom(c).UserID)
			if err != nil {
				WriteInternalError(c, err, "record override")
				return
			}
			recordOverrideAudit(c, deps, audit.ActionShadowOverrideSet, o)
		}
		recordGuardrailWarnings(c, deps, reg, warnings)
		c.JSON(http.StatusCreated, reservationResult{Reservation: r, Warnings: warnings})
	}
}

// checkHostedElsewhere refuses (409) a reservation that covers a package
// another hosted registry already holds, and reports whether the reservation
// may go ahead. A tenant's package names are its own data: the search reaches
// other tenants only for an organization-wide reservation, and what it finds
// there is never named.
func checkHostedElsewhere(c *gin.Context, deps Deps, tenantID string, reg registries.Registry, pattern string, orgWide bool) bool {
	if deps.HostedNameFinders == nil {
		return true
	}
	scope := reservations.ScopeTenant
	if orgWide {
		scope = reservations.ScopeOrganization
	}
	found, ok, err := deps.HostedNameFinders.FindForPattern(c.Request.Context(), scope, tenantID, reg.Ecosystem, pattern, reg.ID)
	if err != nil {
		WriteInternalError(c, err, "check hosted names")
		return false
	}
	// A finder that ignores its scope still cannot reveal another tenant's
	// names to a caller without organization authority.
	if !ok || (!orgWide && found.TenantID != tenantID) {
		return true
	}
	msg := "a package this pattern covers already exists in another hosted registry"
	if found.TenantID == tenantID {
		msg = "the package " + strconv.Quote(found.Name) + " already exists in hosted registry " + found.RegistryID + ", which this pattern covers; remove and purge it there first"
	}
	WriteError(c, http.StatusConflict, CodeConflict, msg, FieldError{Field: "pattern", Message: "covers a name hosted in another registry"})
	return false
}

// listReservationsHandler lists a hosted registry's reservations.
//
// @Summary		List a hosted registry's reservations
// @Description	Requires the `registries:admin` permission on `tenant_id`. Includes the registry's
// @Description	strict mode setting so the effect of the reservations is visible.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	object{data=[]reservations.Reservation,strict_mode=bool}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: the registry is not hosted"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/reservations [get]
func listReservationsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		if reg.Kind != registries.KindHosted {
			validationFailure(c, "registry_id", "reservations apply to hosted registries only")
			return
		}
		rs, err := deps.Reservations.List(ctx, tenantID, reg.ID)
		if err != nil {
			writeReservationError(c, tenantID, err, "list reservations")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": rs, "strict_mode": reg.StrictMode == nil || *reg.StrictMode})
	}
}

// removeReservationHandler releases a reserved name.
//
// @Summary		Remove a reservation
// @Description	Requires the `registries:admin` permission on `tenant_id`, and `org_settings:write`
// @Description	for an organization-wide reservation. Works whatever the
// @Description	license state and the registry's state, so a removed registry's names can be
// @Description	released. Removing a reservation does not delete anything already published; the
// @Description	ever-hosted record keeps blocking mirrors for names that were published.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			registry_id		path	string	true	"Registry ID"
// @Param			reservation_id	path	string	true	"Reservation ID"
// @Success		204
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch, insufficient permission, or an organization-wide reservation without org_settings:write"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/reservations/{reservation_id} [delete]
func removeReservationHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		reg, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		// An organization-wide reservation is the organization's policy:
		// lifting it takes what making it took.
		if !HasPermission(PrincipalFrom(c), rbac.PermissionOrgSettingsWrite) {
			existing, err := deps.Reservations.List(ctx, tenantID, reg.ID)
			if err != nil {
				writeReservationError(c, tenantID, err, "list reservations")
				return
			}
			for _, r := range existing {
				if r.ID == c.Param("reservation_id") && !r.TenantOnly {
					WriteError(c, http.StatusForbidden, CodeForbidden, "removing an organization-wide reservation requires org_settings:write")
					return
				}
			}
		}
		r, err := deps.Reservations.Remove(ctx, tenantID, reg.ID, c.Param("reservation_id"))
		if err != nil {
			writeReservationError(c, tenantID, err, "remove reservation")
			return
		}
		invalidateDeny(deps, reg.Ecosystem)
		recordReservationAudit(c, deps, audit.ActionReservationRemove, reg, r)
		c.Status(http.StatusNoContent)
	}
}
