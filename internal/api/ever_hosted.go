package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

func recordEverHostedAudit(c *gin.Context, deps Deps, action string, rec reservations.EverHosted, extra map[string]any) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = rec.TenantID
	for k, v := range extra {
		event.Metadata[k] = v
	}
	event.Metadata["ecosystem"] = string(rec.Ecosystem)
	event.Metadata["name"] = rec.Name
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// listEverHostedHandler lists the names ever published to the tenant's
// hosted registries.
//
// @Summary		List ever-hosted names
// @Description	Requires the `registries:admin` permission on `tenant_id`. Every name ever published
// @Description	to a hosted registry of the tenant is recorded, and the tenant's mirrors refuse to serve
// @Description	it (hostname-addressed registries and classic Helm excepted). Names are normalised
// @Description	for their ecosystem; a Maven name is `groupId:artifactId`.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	false	"Only this ecosystem"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]reservations.EverHosted,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor or ecosystem"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/ever-hosted [get]
func listEverHostedHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		filter := reservations.EverHostedFilter{Cursor: c.Query("cursor")}
		if raw := c.Query("ecosystem"); raw != "" {
			eco, ok := ecosystem.Parse(raw)
			if !ok {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "unknown ecosystem")
				return
			}
			filter.Ecosystem = eco
		}
		filter.Limit, _ = strconv.Atoi(c.Query("limit"))
		page, err := deps.EverHosted.List(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list ever-hosted names")
			return
		}
		records := page.Records
		if records == nil {
			records = []reservations.EverHosted{}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// releaseEverHostedHandler removes a name from the ever-hosted record.
//
// @Summary		Release an ever-hosted name
// @Description	Requires the `registries:admin` permission on `tenant_id`. Removes the name from the
// @Description	ever-hosted record so the tenant's mirrors can serve it again, and writes an audit
// @Description	event. It is allowed outright when every version of the name has been purged from every
// @Description	hosted registry of the tenant; otherwise it needs `confirm=true`, and the audit event
// @Description	records the confirmation. A reservation that covers the name keeps denying it. Allowed
// @Description	whatever the license state.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package name (Maven: groupId:artifactId)"
// @Param			confirm		query	bool	false	"Release the name although versions of it may still be hosted"
// @Success		204
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: the name is not in the record"
// @Failure		409	{object}	ErrorEnvelope	"conflict: versions may still be hosted and confirm was not given"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: missing or invalid ecosystem, name or confirm"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/ever-hosted [delete]
func releaseEverHostedHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		name := c.Query("name")
		eco, ok := ecosystem.Parse(c.Query("ecosystem"))
		if !ok || !registries.KindAllowed(eco, registries.KindHosted) {
			validationFailure(c, "ecosystem", "must be one of "+hostedEcosystemNames())
			return
		}
		if _, err := reservations.NameKey(eco, name); err != nil {
			validationFailure(c, "name", "is required and must be a valid package name for the ecosystem (Maven: groupId:artifactId)")
			return
		}
		confirm := false
		if raw := c.Query("confirm"); raw != "" {
			var err error
			if confirm, err = strconv.ParseBool(raw); err != nil {
				validationFailure(c, "confirm", "must be true or false")
				return
			}
		}

		ctx := c.Request.Context()
		hosted, err := deps.EverHosted.Has(ctx, tenantID, eco, name)
		if err != nil {
			WriteInternalError(c, err, "release ever-hosted name")
			return
		}
		if !hosted {
			WriteError(c, http.StatusNotFound, CodeNotFound, "name is not in the ever-hosted record")
			return
		}

		// With no purge check wired, nothing is known to be purged, so
		// only an explicit confirmation releases the name.
		allPurged := false
		if deps.EverHostedPurgeCheck != nil {
			if allPurged, err = deps.EverHostedPurgeCheck.AllVersionsPurged(ctx, tenantID, eco, name); err != nil {
				WriteInternalError(c, err, "check purged versions")
				return
			}
		}
		if !allPurged && !confirm {
			WriteError(c, http.StatusConflict, CodeConflict,
				"versions of this name may still be hosted; purge them first or pass confirm=true to release the name anyway",
				FieldError{Field: "confirm", Message: "required while versions may remain"})
			return
		}

		rec, err := deps.EverHosted.Remove(ctx, tenantID, eco, name)
		if errors.Is(err, reservations.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "name is not in the ever-hosted record")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "release ever-hosted name")
			return
		}
		if deps.DenyInvalidator != nil {
			deps.DenyInvalidator.Invalidate(tenantID, eco)
		}
		recordEverHostedAudit(c, deps, audit.ActionEverHostedRelease, rec, map[string]any{
			"all_versions_purged": allPurged,
			"confirmed":           confirm,
		})
		c.Status(http.StatusNoContent)
	}
}
