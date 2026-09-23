// audit_events.go implements the tenant-wide durable audit-trail list —
// the "exportable" read side of internal/audit's durable Store, gated
// by the deliberately narrow audit:read permission (see
// rbac.PermissionAuditRead's doc) rather than governance:read: audit-
// trail visibility is compliance-sensitive in its own right, not an
// artifact-governance concern.
package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// auditEventRow is one row of the tenant audit-trail list.
// TenantID/OrganizationID carry omitempty since most rows are scoped to
// exactly the tenant already named by the request path — they're only
// interesting when a row happens to also be organization-scoped (see
// audit.Event's own doc on why both can be empty).
type auditEventRow struct {
	Actor          string    `json:"actor"`
	Action         string    `json:"action"`
	Artifact       string    `json:"artifact,omitempty"`
	Detail         string    `json:"detail,omitempty"`
	TenantID       string    `json:"tenant_id,omitempty"`
	OrganizationID string    `json:"organization_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// @Summary		List this tenant's durable audit trail
// @Description	Requires audit:read (granted to RoleAdmin/RoleSecurityManager/RoleAuditor only — see rbac.PermissionAuditRead's doc, decision 14's compliance-visibility carve-out). Newest first (created_at DESC).
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit		query	int		false	"Page size"
// @Success		200	{object}	object{data=[]auditEventRow,meta=paginationMeta}
// @Failure		400	{object}	APIError	"bad_request: invalid cursor"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/audit-events [get]
func listAuditEventsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.AuditStore == nil {
			c.JSON(http.StatusOK, gin.H{"data": []auditEventRow{}, "meta": paginationMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := audit.Filter{
			Cursor: c.Query("cursor"),
			Limit:  limit,
		}

		ctx := c.Request.Context()
		page, err := deps.AuditStore.ListForTenant(ctx, tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list audit events")
			return
		}

		rows := make([]auditEventRow, len(page.Rows))
		for i, e := range page.Rows {
			rows[i] = auditEventRow{
				Actor:          e.Actor,
				Action:         e.Action,
				Artifact:       e.Artifact,
				Detail:         e.Detail,
				TenantID:       e.TenantID,
				OrganizationID: e.OrganizationID,
				CreatedAt:      e.CreatedAt,
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"data": rows,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}
