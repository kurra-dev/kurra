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
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// auditEventRow is one row of the audit trail. tenant_id and
// organization_id are omitted when a row is already scoped to the
// tenant or organization named in the request path, and populated only
// when relevant beyond that — for example, an organization-wide event
// has no single associated tenant.
type auditEventRow struct {
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	Artifact string `json:"artifact,omitempty"`
	// Detail is the free-text line of events recorded before metadata
	// carried their context; newer events omit it.
	Detail         string `json:"detail,omitempty"`
	TenantID       string `json:"tenant_id,omitempty"`
	OrganizationID string `json:"organization_id,omitempty"`
	// Metadata is the event's context: the ids, names and values it
	// touched, "changes" ({field: {old, new}}) for a settings or policy
	// write, and the client "ip" for a request. The user agent is left
	// out. Keys vary by action; absent when the event has none.
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
} //@name AuditEvent

// feedRedactedMetadataKeys are the metadata keys the audit feeds never
// return; the audit export still carries them.
var feedRedactedMetadataKeys = map[string]bool{audit.MetaUserAgent: true}

// toAuditEventRow renders e for the audit feeds.
func toAuditEventRow(e audit.Event) auditEventRow {
	return auditEventRow{
		Actor:          e.Actor,
		Action:         e.Action,
		Artifact:       e.Artifact,
		Detail:         e.Detail,
		TenantID:       e.TenantID,
		OrganizationID: e.OrganizationID,
		Metadata:       feedMetadata(e.Metadata),
		CreatedAt:      e.CreatedAt,
	}
}

// feedMetadata copies m without the redacted keys, nil when nothing is left.
func feedMetadata(m map[string]any) map[string]any {
	var out map[string]any
	for k, v := range m {
		if feedRedactedMetadataKeys[k] {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(m))
		}
		out[k] = v
	}
	return out
}

func toAuditEventRows(events []audit.Event) []auditEventRow {
	rows := make([]auditEventRow, len(events))
	for i, e := range events {
		rows[i] = toAuditEventRow(e)
	}
	return rows
}

// @Summary		List this tenant's durable audit trail
// @Description	Requires the audit:read permission, granted only to the `admin`, `security_manager`, and `auditor` roles. Newest first (created_at DESC).
// @Description	Each event's `metadata` is its structured context, without the request origin (`ip`, `user_agent`).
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

		c.JSON(http.StatusOK, gin.H{
			"data": toAuditEventRows(page.Rows),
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
	}
	var ok bool
	if filter.Actor, filter.Actors, ok = ParseMultiValueQuery(c, "actor"); !ok {
		return audit.Filter{}, false
	}
	if filter.Action, filter.Actions, ok = ParseMultiValueQuery(c, "action"); !ok {
		return audit.Filter{}, false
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

// maxMultiValues caps how many repeated values one filter param may carry.
const maxMultiValues = 100

// ParseMultiValueQuery reads a repeatable query param (?k=a&k=b, IN
// semantics): empty values dropped, duplicates collapsed. A single value
// comes back as one (the singular audit.Filter field, so single-value
// requests behave exactly as before), two or more as many. Writes a 400
// and returns ok=false past maxMultiValues. Comma lists are deliberately
// not split: values (actors, tokens) may legitimately contain commas.
func ParseMultiValueQuery(c *gin.Context, name string) (one string, many []string, ok bool) {
	var vals []string
	seen := map[string]bool{}
	for _, v := range c.QueryArray(name) {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		vals = append(vals, v)
	}
	if len(vals) > maxMultiValues {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "too many "+name+" values")
		return "", nil, false
	}
	switch len(vals) {
	case 0:
		return "", nil, true
	case 1:
		return vals[0], nil, true
	}
	return "", vals, true
}

// ParseTenantIDQuery returns the deduplicated repeated ?tenant_id= values
// (nil when none), the shared parse for the org Activity list and export.
func ParseTenantIDQuery(c *gin.Context) ([]string, bool) {
	one, many, ok := ParseMultiValueQuery(c, "tenant_id")
	if !ok {
		return nil, false
	}
	if one != "" {
		return []string{one}, true
	}
	return many, true
}

// @Summary		List an organization's durable, organization-scoped audit trail
// @Description	Requires the `org_audit:read` permission on `org_id`, held by the owner and auditor
// @Description	organization roles; a tenant's `audit:read` does not grant it. Only returns events
// @Description	with no single tenant (organization rename/delete, org settings updates), never a
// @Description	tenant-scoped event just because that tenant belongs to this organization; see
// @Description	GET .../tenants/{tenant_id}/audit-events for those. Newest first (created_at DESC).
// @Description	Each event's `metadata` is its structured context, without the request origin (`ip`, `user_agent`).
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
// @Failure		403	{object}	ErrorEnvelope	"forbidden: organization mismatch, or insufficient permission"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/audit-events [get]
func listOrgAuditEventsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgAuditRead) {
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

		c.JSON(http.StatusOK, gin.H{
			"data": toAuditEventRows(page.Rows),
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
	// MultiFilter is always true: this server honours repeated
	// tenant_id/actor/action params (IN semantics). A client that sends
	// them but doesn't see it knows it is talking to an older server.
	MultiFilter bool `json:"multi_filter"`
} //@name OrgActivityMeta

// resolveOrgActivityScope turns the org-wide Activity feed's optional
// repeatable ?tenant_id= filter into the (tenantIDs, includeOrgLevel) pair
// audit.Store.ListForOrgTenants needs: every live tenant of orgID, with
// organization-level events included, when unset; or exactly the named
// exactly the named tenants (every one validated as belonging to orgID),
// with organization-level events excluded (they don't belong to any
// tenant, so a tenant-scoped view wouldn't show them), when set.
// Writes its own 400/403/500 and returns ok=false on a malformed or
// foreign tenant_id.
func resolveOrgActivityScope(c *gin.Context, deps Deps, orgID string) (tenantIDs []string, includeOrgLevel bool, ok bool) {
	ctx := c.Request.Context()

	requested, ok := ParseTenantIDQuery(c)
	if !ok {
		return nil, false, false
	}
	if len(requested) > 0 {
		for _, tid := range requested {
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
		}
		return requested, false, true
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
// @Description	Requires the `org_audit:read` permission on `org_id`, held by the owner and auditor
// @Description	organization roles (same requirement as GET .../audit-events). Returns every tenant-scoped event across every live
// @Description	tenant of the organization, plus the organization's own organization-scoped
// @Description	events: the "everything relevant to this organization" view that
// @Description	GET .../audit-events deliberately doesn't provide. Optionally narrowed to
// @Description	tenants (`tenant_id`), identities (`actor`) or actions (`action`); each may be
// @Description	repeated (`?tenant_id=a&tenant_id=b`, IN semantics; max 100 values each, comma
// @Description	lists are not split). Organization-scoped events are excluded when any
// @Description	`tenant_id` is set (they belong to no single tenant). Ordered created_at DESC,
// @Description	id DESC; `meta.next_cursor` is a (created_at, id) keyset cursor. `meta.multi_filter`
// @Description	is true when the server supports repeated filters. Each event's `metadata` is its structured
// @Description	context (for example `ci_actor` and `service_principal_id` of a workload identity exchange),
// @Description	without the request origin (`ip`, `user_agent`).
// @Tags			organizations
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit		query	int		false	"Page size"
// @Param			tenant_id	query	[]string	false	"Narrow to these tenants of this organization (repeatable)"	collectionFormat(multi)
// @Param			actor		query	[]string	false	"Narrow to these identities' events (repeatable)"	collectionFormat(multi)
// @Param			action		query	[]string	false	"Exact action values to filter to (repeatable)"	collectionFormat(multi)
// @Param			from		query	string	false	"RFC3339 lower bound (inclusive) on created_at"
// @Param			to			query	string	false	"RFC3339 upper bound (inclusive) on created_at"
// @Success		200	{object}	object{data=[]auditEventRow,meta=orgActivityMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor, a malformed from/to, or an unknown `tenant_id`"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: organization mismatch, insufficient permission, or `tenant_id` belongs to another organization"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/activity [get]
func listOrgActivityHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgAuditRead) {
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

		c.JSON(http.StatusOK, gin.H{
			"data": toAuditEventRows(page.Rows),
			"meta": orgActivityMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, AvailableActions: actions, MultiFilter: true},
		})
	}
}
