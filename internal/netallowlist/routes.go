package netallowlist

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
)

type createEntryRequest struct {
	Prefix      string `json:"prefix"`
	Description string `json:"description,omitempty"`
} //@name CreateNetworkAllowlistEntryRequest

// entryResponse is one private-network allowlist entry.
type entryResponse struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	Prefix         string `json:"prefix"`
	Description    string `json:"description"`
	// CreatedBy is the id of the user who added the entry; empty when it
	// was added without an attributed user.
	CreatedBy string `json:"created_by"`
	// CreatedByName is that user's display name (their email when they
	// have no name); empty without an attributed user.
	CreatedByName string `json:"created_by_name"`
	CreatedAt     string `json:"created_at"`
} //@name NetworkAllowlistEntry

// listResponse is the list envelope. The allowlist is bounded by
// MaxEntriesPerOrganization, so it is returned whole and Total is the
// number of entries.
type listResponse struct {
	Data []entryResponse `json:"data"`
	Meta listMeta        `json:"meta"`
} //@name NetworkAllowlistList

type listMeta struct {
	Total int `json:"total"`
	// Limit is the most entries one organization may hold.
	Limit int `json:"limit"`
} //@name NetworkAllowlistListMeta

func toEntryResponse(e Entry) entryResponse {
	return entryResponse{
		ID:             e.ID,
		OrganizationID: e.OrganizationID,
		Prefix:         e.Prefix,
		Description:    e.Description,
		CreatedBy:      e.CreatedBy,
		CreatedByName:  e.CreatedByName,
		CreatedAt:      e.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// RegisterAdminRoutes registers this organization's private-network
// allowlist CRUD under /api/v1/organizations/:org_id/network-allowlist —
// admin is the top-level /api/v1 group (router.go's own); this derives its
// own /organizations/:org_id/... subgroup from it. auditLogger is optional
// (nil skips recording) — every mutation is otherwise recorded, since this
// is a security-relevant configuration change. The allowlist weakens SSRF
// protection for every tenant of the organization, so only an organization
// role grants its permissions. profile, when non-nil, supplies the creator
// names the store cannot see (see withProfileNames).
func RegisterAdminRoutes(admin *gin.RouterGroup, store Store, resolver *Resolver, profile api.ProfileResolver, auditLogger *audit.Logger) {
	allowlist := admin.Group("/organizations/:org_id/network-allowlist")
	allowlist.GET("", api.RequireAdminPermission(rbac.PermissionNetworkAllowlistRead), listEntriesHandler(store, profile))
	allowlist.POST("", api.RequireAdminPermission(rbac.PermissionNetworkAllowlistWrite), createEntryHandler(store, resolver, profile, auditLogger))
	allowlist.DELETE("/:entry_id", api.RequireAdminPermission(rbac.PermissionNetworkAllowlistWrite), removeEntryHandler(store, resolver, auditLogger))
}

// withProfileNames sets each entry's CreatedByName to the display name the
// creator's login provider holds, when it holds one. The store resolves
// names from core tables only (GitHub name, else email); a user provisioned
// by another provider, such as an enterprise SSO connection, is known only to
// that provider's resolver. A lookup failure keeps the store's value: a name
// is cosmetic and must not fail the request.
func withProfileNames(ctx context.Context, profile api.ProfileResolver, entries []Entry) {
	if profile == nil {
		return
	}
	names := make(map[string]string)
	for i := range entries {
		id := entries[i].CreatedBy
		if id == "" {
			continue
		}
		name, done := names[id]
		if !done {
			p, ok, err := profile.ResolveProfile(ctx, id)
			switch {
			case err != nil:
				slog.WarnContext(ctx, "resolve network allowlist creator profile", "err", err)
			case ok:
				name = p.Name
			}
			names[id] = name
		}
		if name != "" {
			entries[i].CreatedByName = name
		}
	}
}

// @Summary		List an organization's private-network allowlist
// @Description	Requires the `network_allowlist:read` permission on `org_id`, held by the owner and auditor organization roles.
// @Description	Entries are oldest first (ties by id). An organization holds at most `meta.limit` entries, so the list is
// @Description	returned whole: `meta.total` is the number of entries.
// @Tags			network-allowlist
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string	true	"Organization ID"
// @Success		200	{object}	listResponse
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: organization mismatch, or insufficient permission"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/network-allowlist [get]
func listEntriesHandler(store Store, profile api.ProfileResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !api.RequireOrgPermission(c, orgID, rbac.PermissionNetworkAllowlistRead) {
			return
		}
		entries, err := store.ListEntries(c.Request.Context(), orgID)
		if err != nil {
			api.WriteInternalError(c, err, "list network allowlist entries")
			return
		}
		withProfileNames(c.Request.Context(), profile, entries)
		out := make([]entryResponse, len(entries))
		for i, e := range entries {
			out[i] = toEntryResponse(e)
		}
		c.JSON(http.StatusOK, listResponse{Data: out, Meta: listMeta{Total: len(out), Limit: MaxEntriesPerOrganization}})
	}
}

// @Summary		Add a private-network allowlist entry
// @Description	Requires the `network_allowlist:write` permission on `org_id`, held by the owner organization role.
// @Description	`prefix` is a CIDR (e.g. "10.20.0.0/16", a bare IP becoming /32 or /128) or a hostname pattern
// @Description	(e.g. "artifactory.internal.corp" or "*.internal.corp"). A CIDR must be entirely within a
// @Description	private or link-local range (so "0.0.0.0/0" is refused) and can never include a
// @Description	cloud-metadata address or the local host (loopback, unspecified). The stored prefix is the canonical form. `description` is at most 200 characters.
// @Description	An organization holds at most 100 entries (403 `quota_exceeded`).
// @Tags			network-allowlist
// @Produce		json
// @Security		BearerAuth
// @Param			org_id	path	string				true	"Organization ID"
// @Param			body	body	createEntryRequest	true	"Prefix + optional description"
// @Success		201	{object}	entryResponse
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: organization mismatch or insufficient permission; quota_exceeded: the organization is at its entry limit"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: prefix already allowlisted for this organization (details name `prefix`)"
// @Failure		422	{object}	api.ErrorEnvelope	"validation_error: invalid, too broad, or metadata-overlapping prefix, or an over-long description (details name the field)"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/network-allowlist [post]
func createEntryHandler(store Store, resolver *Resolver, profile api.ProfileResolver, auditLogger *audit.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !api.RequireOrgPermission(c, orgID, rbac.PermissionNetworkAllowlistWrite) {
			return
		}
		var req createEntryRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			api.WriteError(c, http.StatusBadRequest, api.CodeBadRequest, "invalid request body")
			return
		}
		normalized, err := ParsePrefix(req.Prefix)
		if err != nil {
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, err.Error(),
				api.FieldError{Field: "prefix", Message: err.Error()})
			return
		}
		description := strings.TrimSpace(req.Description)
		if utf8.RuneCountInString(description) > MaxDescriptionLength {
			msg := "description must be at most 200 characters"
			api.WriteError(c, http.StatusUnprocessableEntity, api.CodeValidationError, msg,
				api.FieldError{Field: "description", Message: msg})
			return
		}

		ctx := c.Request.Context()
		principal := api.PrincipalFrom(c)
		entry, err := store.AddEntry(ctx, orgID, normalized, description, principal.UserID)
		if api.WriteLimitError(c, err, "the allowlist is full: remove an entry before adding another") {
			return
		}
		if errors.Is(err, ErrPrefixTaken) {
			msg := "this prefix is already allowlisted"
			api.WriteError(c, http.StatusConflict, api.CodeConflict, msg,
				api.FieldError{Field: "prefix", Message: msg})
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "add network allowlist entry")
			return
		}
		if resolver != nil {
			resolver.Invalidate(orgID)
		}
		recordAudit(c, auditLogger, audit.ActionNetworkAllowlistCreate, orgID, principal.Actor(), entry)
		one := []Entry{entry}
		withProfileNames(ctx, profile, one)
		c.JSON(http.StatusCreated, toEntryResponse(one[0]))
	}
}

// @Summary		Remove a private-network allowlist entry
// @Description	Requires the `network_allowlist:write` permission on `org_id`, held by the owner organization role.
// @Tags			network-allowlist
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path	string	true	"Organization ID"
// @Param			entry_id	path	string	true	"Entry ID"
// @Success		204	"no body"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: organization mismatch or insufficient permission"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found"
// @Failure		500	{object}	api.ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/network-allowlist/{entry_id} [delete]
func removeEntryHandler(store Store, resolver *Resolver, auditLogger *audit.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !api.RequireOrgPermission(c, orgID, rbac.PermissionNetworkAllowlistWrite) {
			return
		}
		removed, err := store.RemoveEntry(c.Request.Context(), orgID, c.Param("entry_id"))
		if errors.Is(err, ErrNotFound) {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "entry not found")
			return
		}
		if err != nil {
			api.WriteInternalError(c, err, "remove network allowlist entry")
			return
		}
		if resolver != nil {
			resolver.Invalidate(orgID)
		}
		recordAudit(c, auditLogger, audit.ActionNetworkAllowlistDelete, orgID, api.PrincipalFrom(c).Actor(), removed)
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// recordAudit records a change to entry; a failure is logged, never
// surfaced, as everywhere else.
func recordAudit(c *gin.Context, auditLogger *audit.Logger, action, orgID, actor string, entry Entry) {
	if auditLogger == nil {
		return
	}
	if err := auditLogger.Record(c.Request.Context(), audit.Event{
		Actor:          actor,
		Action:         action,
		Detail:         entry.Prefix,
		OrganizationID: orgID,
		Metadata: map[string]any{
			"entry_id":    entry.ID,
			"prefix":      entry.Prefix,
			"description": entry.Description,
		},
	}); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}
