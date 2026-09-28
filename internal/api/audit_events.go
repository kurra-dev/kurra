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
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// auditEventRow is one row of the audit trail. tenant_id and
// organization_id are omitted when a row is already scoped to the
// tenant or organization named in the request path, and populated only
// when relevant beyond that — for example, an organization-wide event
// has no single associated tenant.
type auditEventRow struct {
	Actor          string    `json:"actor"`
	Action         string    `json:"action"`
	Artifact       string    `json:"artifact,omitempty"`
	Detail         string    `json:"detail,omitempty"`
	TenantID       string    `json:"tenant_id,omitempty"`
	OrganizationID string    `json:"organization_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
} //@name AuditEvent

// @Summary		List this tenant's durable audit trail
// @Description	Requires the audit:read permission, granted only to the `admin`, `security_manager`, and `auditor` roles. Newest first (created_at DESC).
// @Tags			audit
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit		query	int		false	"Page size"
// @Param			action		query	string	false	"Exact action value to filter to"
// @Param			from		query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to			query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]auditEventRow,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor, or a malformed from/to"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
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

		filter, ok := parseAuditListQuery(c)
		if !ok {
			return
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

// parseAuditListQuery reads the cursor/limit/action/actor/from/to query
// params shared by the tenant-, organization-, and org-wide-activity
// audit-trail list handlers into an audit.Filter, writing a 400 and
// returning ok=false on a malformed from/to — same shape
// listAuditEventsHandler already used before this was factored out for
// listOrgAuditEventsHandler/listOrgActivityHandler to share. actor is
// exposed here (unlike listMyActivityHandler, which sets Filter.Actor
// itself to the caller's own identity and never reads this param) so an
// admin/auditor can narrow any of these lists to one identity's events —
// the org-wide Activity feed's "user" filter.
func parseAuditListQuery(c *gin.Context) (audit.Filter, bool) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	filter := audit.Filter{
		Cursor: c.Query("cursor"),
		Limit:  limit,
		Action: c.Query("action"),
		Actor:  c.Query("actor"),
	}
	if raw := c.Query("from"); raw != "" {
		from, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid from")
			return audit.Filter{}, false
		}
		filter.From = from
	}
	if raw := c.Query("to"); raw != "" {
		to, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid to")
			return audit.Filter{}, false
		}
		filter.To = to
	}
	return filter, true
}

// @Summary		List an organization's durable, organization-scoped audit trail
// @Description	Requires the `owner` organization role on `org_id`, a compliance-sensitive
// @Description	surface, with the same restrictive posture as the tenant-scoped equivalent's
// @Description	audit:read requirement. Only returns events with no single tenant (organization
// @Description	rename/delete, org settings updates), never a tenant-scoped event just because
// @Description	that tenant belongs to this organization; see GET .../tenants/{tenant_id}/audit-events
// @Description	for those. Newest first (created_at DESC).
// @Tags			audit
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Param			cursor	query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit	query	int		false	"Page size"
// @Param			action	query	string	false	"Exact action value to filter to"
// @Param			from	query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to		query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]auditEventRow,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor, or a malformed from/to"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: organization mismatch, or insufficient organization role"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/audit-events [get]
func listOrgAuditEventsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}
		if deps.AuditStore == nil {
			c.JSON(http.StatusOK, gin.H{"data": []auditEventRow{}, "meta": paginationMeta{}})
			return
		}

		filter, ok := parseAuditListQuery(c)
		if !ok {
			return
		}

		page, err := deps.AuditStore.ListForOrganization(c.Request.Context(), orgID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list organization audit events")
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

// orgActivityMeta is the pagination and filtering metadata for the
// organization activity feed: next_cursor and has_more for pagination,
// plus available_actions — the set of action values currently present
// given the active tenant_id/from/to scope, useful for populating an
// action filter.
type orgActivityMeta struct {
	NextCursor       string   `json:"next_cursor,omitempty"`
	HasMore          bool     `json:"has_more"`
	AvailableActions []string `json:"available_actions"`
} //@name OrgActivityMeta

// resolveOrgActivityScope turns the org-wide Activity feed's optional
// ?tenant_id= filter into the (tenantIDs, includeOrgLevel) pair
// audit.Store.ListForOrgTenants needs: every live tenant of orgID, with
// organization-level events included, when unset; or exactly the named
// tenant, with organization-level events excluded (they don't belong to
// any tenant, so a tenant-scoped view wouldn't show them), when set.
// Writes its own 400/403/500 and returns ok=false on a malformed or
// foreign tenant_id.
func resolveOrgActivityScope(c *gin.Context, deps Deps, orgID string) (tenantIDs []string, includeOrgLevel bool, ok bool) {
	ctx := c.Request.Context()

	if tid := c.Query("tenant_id"); tid != "" {
		tenant, err := deps.Tenancy.GetTenant(ctx, tid)
		if errors.Is(err, tenancy.ErrNotFound) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "tenant not found")
			return nil, false, false
		}
		if err != nil {
			WriteInternalError(c, err, "resolve activity tenant filter")
			return nil, false, false
		}
		if tenant.OrganizationID != orgID {
			WriteError(c, http.StatusForbidden, CodeForbidden, "tenant does not belong to this organization")
			return nil, false, false
		}
		return []string{tid}, false, true
	}

	var ids []string
	cursor := ""
	for {
		page, err := deps.Tenancy.ListTenantsForOrg(ctx, orgID, tenancy.TenantListFilter{Cursor: cursor, Limit: pagination.MaxLimit})
		if err != nil {
			WriteInternalError(c, err, "list organization tenants")
			return nil, false, false
		}
		for _, t := range page.Records {
			ids = append(ids, t.ID)
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	return ids, true, true
}

// @Summary		List an organization's aggregate activity feed
// @Description	Requires the `owner` organization role on `org_id` (same requirement as
// @Description	GET .../audit-events). Returns every tenant-scoped event across every live
// @Description	tenant of the organization, plus the organization's own organization-scoped
// @Description	events: the "everything relevant to this organization" view that
// @Description	GET .../audit-events deliberately doesn't provide. Optionally narrowed to one
// @Description	tenant (`tenant_id`) or one identity (actor), in which case organization-scoped
// @Description	events are excluded when `tenant_id` is set (they belong to no single tenant).
// @Description	Newest first.
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit		query	int		false	"Page size"
// @Param			tenant_id	query	string	false	"Narrow to one tenant of this organization"
// @Param			actor		query	string	false	"Narrow to one identity's events"
// @Param			action		query	string	false	"Exact action value to filter to"
// @Param			from		query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to			query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]auditEventRow,meta=orgActivityMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor, a malformed from/to, or an unknown `tenant_id`"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: organization mismatch, insufficient organization role, or `tenant_id` belongs to another organization"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/activity [get]
func listOrgActivityHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !sameOrg(c, deps, orgID, tenancy.OrgRoleOwner) {
			return
		}
		if deps.AuditStore == nil {
			c.JSON(http.StatusOK, gin.H{"data": []auditEventRow{}, "meta": orgActivityMeta{AvailableActions: []string{}}})
			return
		}

		filter, ok := parseAuditListQuery(c)
		if !ok {
			return
		}

		tenantIDs, includeOrgLevel, ok := resolveOrgActivityScope(c, deps, orgID)
		if !ok {
			return
		}

		ctx := c.Request.Context()
		page, err := deps.AuditStore.ListForOrgTenants(ctx, orgID, tenantIDs, includeOrgLevel, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list organization activity")
			return
		}

		actionFilter := filter
		actionFilter.Cursor = ""
		actions, err := deps.AuditStore.ListDistinctActionsForOrgTenants(ctx, orgID, tenantIDs, includeOrgLevel, actionFilter)
		if err != nil {
			WriteInternalError(c, err, "list organization activity actions")
			return
		}
		sort.Strings(actions)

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
			"meta": orgActivityMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, AvailableActions: actions},
		})
	}
}
