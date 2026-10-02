package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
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
} //@name AddReservationRequest

// writeReservationError maps the reservation store's errors to the admin
// API's shared error shapes. A conflict names the other reservation only
// when it belongs to the caller's own tenant; one held by another tenant of
// the organisation is reported without identifying it.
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
			"pattern overlaps a reservation held by another tenant of your organization",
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
// @Description	hosted registries. Reservations are unique across the organization: a pattern that
// @Description	overlaps another reservation of the same ecosystem, in any registry of any tenant of
// @Description	the organization, is a 409 (for example `@acme` and `@acme/foo`, or `com.acme` and
// @Description	`com.acme.billing`, but not `com.acme` and `com.acmecorp`). The 409 names the
// @Description	conflicting reservation only when it belongs to this tenant. Only hosted registries
// @Description	have reservations.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			registry_id	path	string					true	"Registry ID"
// @Param			body		body	addReservationRequest	true	"Reservation"
// @Success		201	{object}	reservations.Reservation
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the license does not include hosted registries"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: overlaps an existing reservation, or the registry is removed"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: invalid pattern, or the registry is not hosted"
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
		r, err := deps.Reservations.Add(ctx, tenantID, reg.ID, req.Pattern, PrincipalFrom(c).UserID)
		if err != nil {
			writeReservationError(c, tenantID, err, "add reservation")
			return
		}
		invalidateDeny(deps, reg.Ecosystem)
		recordReservationAudit(c, deps, audit.ActionReservationAdd, reg, r)
		c.JSON(http.StatusCreated, r)
	}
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
// @Description	Requires the `registries:admin` permission on `tenant_id`. Works whatever the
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
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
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
