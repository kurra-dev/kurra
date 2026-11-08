package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var (
	blockedArtifactGates    = policy.Gates
	blockedArtifactStatuses = []string{blockindex.StatusActive, blockindex.StatusResolved, blockindex.StatusExcepted}
)

type blockedArtifactResponse struct {
	ID        string `json:"id"`
	TenantID  string `json:"tenant_id"`
	Ecosystem string `json:"ecosystem"`
	// Hosted is true for a package published to one of the tenant's hosted
	// registries and false for one of a mirror's.
	Hosted  bool   `json:"hosted"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	// Gate is the check that refused the artifact.
	Gate         string   `json:"gate" enums:"governance,advisory,advisory_unavailable,license,reputation,min_age,signature,attestation"`
	Reasons      []string `json:"reasons"`
	ReferenceIDs []string `json:"reference_ids"`
	// References describes each reference id (title, severity and a link),
	// on the single-entry and re-check routes only.
	References     []blockedReferenceResponse `json:"references,omitempty"`
	FirstBlockedAt time.Time                  `json:"first_blocked_at"`
	LastBlockedAt  time.Time                  `json:"last_blocked_at"`
	// BlockCount counts refused downloads.
	BlockCount int64      `json:"block_count"`
	Status     string     `json:"status" enums:"active,resolved,excepted"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	// AvailableAt is when a version refused for its release age clears the
	// policy; the entry resolves then.
	AvailableAt *time.Time `json:"available_at,omitempty"`
	// BlockedByID is the user who set a manual block (the governance gate)
	// and BlockedByName their email; absent for an automated gate and for
	// an entry recorded before blockers were.
	BlockedByID   string `json:"blocked_by_id,omitempty"`
	BlockedByName string `json:"blocked_by_name,omitempty"`
	// ResolvedByID is the actor whose action resolved or excepted the entry
	// (a user id, or a service principal or token reference) and
	// ResolvedByName their display name when known; absent when the system
	// did it or nobody was recorded.
	ResolvedByID   string `json:"resolved_by_id,omitempty"`
	ResolvedByName string `json:"resolved_by_name,omitempty"`
	// Resolution is what moved the entry out of active: the manual block
	// was removed, an exception was set, a re-check found it no longer
	// refused (or excepted), or the minimum release age passed. Absent while
	// active and on entries changed before causes were recorded.
	Resolution string `json:"resolution,omitempty" enums:"block_removed,exception,recheck,release_age"`
}

type blockedArtifactListResponse struct {
	Data []blockedArtifactResponse `json:"data"`
	Meta struct {
		Limit      int    `json:"limit"`
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor,omitempty"`
	} `json:"meta"`
}

// blockedReferenceResponse is one advisory or rule a refusal matched.
type blockedReferenceResponse struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	Severity string `json:"severity,omitempty"`
	// URL is where the advisory is described; absent when none is known.
	URL string `json:"url,omitempty"`
}

// referenceDetails describes e's reference ids: npm advisories from the
// advisory cache, other ecosystems' OSV ids from the OSV store and osv.dev.
// Lookups are best effort; an id with nothing found is returned bare.
func referenceDetails(ctx context.Context, deps Deps, e blockindex.Entry) []blockedReferenceResponse {
	if len(e.References) == 0 {
		return nil
	}
	known := map[string]blockedReferenceResponse{}
	if e.Ecosystem == advisory.EcosystemNPM && deps.Advisory != nil && deps.Advisory.Store != nil {
		version := e.Version
		if version == "" {
			version, _ = fileversion.NPM(e.Name, e.Path)
		}
		if entry, ok, err := deps.Advisory.Store.Get(ctx, advisory.EcosystemNPM, e.Name, version); err == nil && ok {
			for _, a := range advisory.ParseRawAdvisories(entry.Advisories) {
				known[a.ID.String()] = blockedReferenceResponse{ID: a.ID.String(), Title: a.Title, Severity: a.Severity, URL: a.URL}
			}
		}
	} else if deps.OSV != nil {
		if records, err := deps.OSV.FindAffecting(ctx, e.Ecosystem, e.Name); err == nil {
			for _, r := range records {
				known[r.VulnerabilityID] = blockedReferenceResponse{ID: r.VulnerabilityID, Title: r.Summary}
			}
		}
	}
	out := make([]blockedReferenceResponse, len(e.References))
	for i, id := range e.References {
		ref, ok := known[id]
		if !ok {
			ref = blockedReferenceResponse{ID: id}
		}
		if ref.URL == "" && e.Ecosystem != advisory.EcosystemNPM {
			ref.URL = "https://osv.dev/vulnerability/" + url.PathEscape(id)
		}
		out[i] = ref
	}
	return out
}

func toBlockedArtifactResponse(e blockindex.Entry) blockedArtifactResponse {
	eco, hosted := catalog.SplitEcosystem(e.Ecosystem)
	r := blockedArtifactResponse{
		ID: e.ID, TenantID: e.TenantID, Ecosystem: eco, Hosted: hosted, Name: e.Name, Version: e.Version, Path: e.Path,
		Gate: e.Gate, Reasons: e.Reasons, ReferenceIDs: e.References,
		FirstBlockedAt: e.FirstBlockedAt.UTC(), LastBlockedAt: e.LastBlockedAt.UTC(),
		BlockCount: e.BlockCount, Status: e.Status, ResolvedAt: utcPtr(e.ResolvedAt), AvailableAt: utcPtr(e.AvailableAt),
		BlockedByID: e.BlockedBy, BlockedByName: e.BlockedByName,
		ResolvedByID: e.ResolvedBy, ResolvedByName: e.ResolvedByName, Resolution: e.Resolution,
	}
	if r.Reasons == nil {
		r.Reasons = []string{}
	}
	if r.ReferenceIDs == nil {
		r.ReferenceIDs = []string{}
	}
	return r
}

// listBlockedArtifactsHandler lists artifacts a gate refused for the tenant.
//
// @Summary		List blocked artifacts
// @Description	Requires `governance:read`. Every artifact a gate blocked for this tenant (manual governance, advisory
// @Description	checks, license policy, typosquat reputation, minimum release age), including ones never cached because
// @Description	the block stopped the first pull. Newest first. status, gate and ecosystem each accept a comma-separated
// @Description	or repeated list; an unknown status or gate is a 422. An ecosystem covers its mirrors' packages and those
// @Description	published to its hosted registries; hosted narrows the list to one of the two, and given alone covers every
// @Description	ecosystem. block_count counts refused downloads.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			status		query		string	false	"Statuses"	Enums(active,resolved,excepted)
// @Param			gate		query		string	false	"Gates"	Enums(governance,advisory,advisory_unavailable,license,reputation,min_age,signature,attestation)
// @Param			ecosystem	query		string	false	"Ecosystems"
// @Param			hosted		query		bool	false	"true for packages published to a hosted registry only, false for mirrors' only"
// @Param			q			query		string	false	"Substring of the package name"
// @Param			cursor		query		string	false	"Opaque cursor from meta.next_cursor"
// @Param			limit		query		int		false	"Page size (default 50, max 200)"
// @Success		200			{object}	blockedArtifactListResponse
// @Failure		400			{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403			{object}	ErrorEnvelope	"forbidden"
// @Failure		422			{object}	ErrorEnvelope	"validation_error"
// @Failure		500			{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/security/blocked-artifacts [get]
func listBlockedArtifactsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		f, ok := parseBlockedFilter(c)
		if !ok {
			return
		}
		writeBlockedPage(c, deps, []string{tenantID}, f)
	}
}

// listOrgBlockedArtifactsHandler lists artifacts a gate refused across the
// organization's tenants.
//
// @Summary		List blocked artifacts across an organization
// @Description	Requires `org_security:read` (owner and auditor organization roles). The tenant route's list across
// @Description	every tenant of the organization, newest refusal first; each entry names its tenant_id. The same filters
// @Description	apply, plus tenant (tenant ids, comma-separated or repeated; one outside the organization is a 422).
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			org_id		path		string	true	"Organization ID"
// @Param			tenant		query		string	false	"Tenant IDs"
// @Param			status		query		string	false	"Statuses"	Enums(active,resolved,excepted)
// @Param			gate		query		string	false	"Gates"	Enums(governance,advisory,advisory_unavailable,license,reputation,min_age,signature,attestation)
// @Param			ecosystem	query		string	false	"Ecosystems"
// @Param			hosted		query		bool	false	"true for packages published to a hosted registry only, false for mirrors' only"
// @Param			q			query		string	false	"Substring of the package name"
// @Param			cursor		query		string	false	"Opaque cursor from meta.next_cursor"
// @Param			limit		query		int		false	"Page size (default 50, max 200)"
// @Success		200			{object}	blockedArtifactListResponse
// @Failure		400			{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403			{object}	ErrorEnvelope	"forbidden"
// @Failure		422			{object}	ErrorEnvelope	"validation_error"
// @Failure		500			{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/organizations/{org_id}/security/blocked-artifacts [get]
func listOrgBlockedArtifactsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID := c.Param("org_id")
		if !RequireOrgPermission(c, orgID, rbac.PermissionOrgSecurityRead) {
			return
		}
		tenantIDs, err := orgTenantIDs(c, deps, orgID)
		if err != nil {
			WriteInternalError(c, err, "list organization tenants")
			return
		}
		requested, ok := parseListFilterValues(c, "tenant", tenantIDs)
		if !ok {
			return
		}
		if len(requested) > 0 {
			tenantIDs = requested
		}
		f, ok := parseBlockedFilter(c)
		if !ok {
			return
		}
		writeBlockedPage(c, deps, tenantIDs, f)
	}
}

// orgTenantIDs lists every live tenant id of the organization.
func orgTenantIDs(c *gin.Context, deps Deps, orgID string) ([]string, error) {
	if deps.Tenancy == nil {
		return []string{}, nil
	}
	ids := []string{}
	filter := tenancy.TenantListFilter{Limit: pagination.MaxLimit}
	for {
		page, err := deps.Tenancy.ListTenantsForOrg(c.Request.Context(), orgID, filter)
		if err != nil {
			return nil, err
		}
		for _, t := range page.Records {
			ids = append(ids, t.ID)
		}
		if !page.HasMore {
			return ids, nil
		}
		filter.Cursor = page.NextCursor
	}
}

// parseBlockedFilter reads the list filters, writing a 422 for a bad one.
func parseBlockedFilter(c *gin.Context) (blockindex.Filter, bool) {
	f := blockindex.Filter{Q: c.Query("q"), Cursor: c.Query("cursor"), Limit: pagination.DefaultLimit}
	var ok bool
	if f.Statuses, ok = parseListFilterValues(c, "status", blockedArtifactStatuses); !ok {
		return f, false
	}
	if f.Gates, ok = parseListFilterValues(c, "gate", blockedArtifactGates); !ok {
		return f, false
	}
	if f.Ecosystems, ok = parseListFilterValues(c, "ecosystem", nil); !ok {
		return f, false
	}
	ecosystems, fault := FilteredEcosystems(c, f.Ecosystems)
	if fault != nil {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid "+fault.Field, *fault)
		return f, false
	}
	f.Ecosystems = ecosystems
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid limit",
				FieldError{Field: "limit", Message: "must be a positive integer"})
			return f, false
		}
		f.Limit = min(limit, pagination.MaxLimit)
	}
	return f, true
}

func writeBlockedPage(c *gin.Context, deps Deps, tenantIDs []string, f blockindex.Filter) {
	var resp blockedArtifactListResponse
	resp.Data = []blockedArtifactResponse{}
	resp.Meta.Limit = f.Limit
	if deps.BlockedArtifacts == nil {
		c.JSON(http.StatusOK, resp)
		return
	}
	page, err := deps.BlockedArtifacts.ListAcross(c.Request.Context(), tenantIDs, f)
	if errors.Is(err, pagination.ErrInvalidCursor) {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
		return
	}
	if err != nil {
		WriteInternalError(c, err, "list blocked artifacts")
		return
	}
	for _, e := range page.Entries {
		resp.Data = append(resp.Data, toBlockedArtifactResponse(e))
	}
	resp.Meta.HasMore = page.NextCursor != ""
	resp.Meta.NextCursor = page.NextCursor
	c.JSON(http.StatusOK, resp)
}

// recheckBlockedArtifactHandler re-evaluates one indexed refusal now.
//
// @Summary		Re-check a blocked artifact
// @Description	Requires `governance:write`. Re-runs the gate that refused the artifact against current data
// @Description	(advisories, policy, overrides) and returns the entry with its new status: resolved when it is no
// @Description	longer refused, excepted when an exception covers it, otherwise active. The same re-check runs hourly.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			entry_id	path		string	true	"Entry ID"
// @Success		200			{object}	blockedArtifactResponse
// @Failure		403			{object}	ErrorEnvelope	"forbidden"
// @Failure		404			{object}	ErrorEnvelope	"not_found"
// @Failure		422			{object}	ErrorEnvelope	"validation_error: this gate cannot be re-checked"
// @Failure		500			{object}	ErrorEnvelope	"internal_error"
// @Failure		501			{object}	ErrorEnvelope	"not_implemented"
// @Failure		502			{object}	ErrorEnvelope	"bad_gateway: advisory data could not be read"
// @Router			/api/v1/tenants/{tenant_id}/security/blocked-artifacts/{entry_id}/recheck [post]
func recheckBlockedArtifactHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.BlockedArtifacts == nil || deps.BlockRechecker == nil {
			WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "re-checking blocked artifacts is not available")
			return
		}
		ctx := c.Request.Context()
		e, err := deps.BlockedArtifacts.Get(ctx, tenantID, c.Param("entry_id"))
		if errors.Is(err, blockindex.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "blocked artifact not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get blocked artifact")
			return
		}
		if !slices.Contains(deps.BlockRechecker.Gates(), e.Gate) {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "this gate cannot be re-checked",
				FieldError{Field: "gate", Message: "not re-checkable"})
			return
		}
		principal := PrincipalFrom(c)
		updated, err := blockindex.Recheck(ctx, deps.BlockedArtifacts, deps.BlockRechecker, principal.OrganizationID, e, principal.Actor())
		if err != nil {
			slog.WarnContext(ctx, "recheck blocked artifact", "entry_id", e.ID, "err", err)
			WriteError(c, http.StatusBadGateway, CodeBadGateway, "the check could not be completed; try again later")
			return
		}
		resp := toBlockedArtifactResponse(updated)
		resp.References = referenceDetails(ctx, deps, updated)
		c.JSON(http.StatusOK, resp)
	}
}

// getBlockedArtifactHandler returns one indexed refusal.
//
// @Summary		Get a blocked artifact
// @Description	Requires `governance:read`.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			entry_id	path		string	true	"Entry ID"
// @Success		200			{object}	blockedArtifactResponse
// @Failure		403			{object}	ErrorEnvelope	"forbidden"
// @Failure		404			{object}	ErrorEnvelope	"not_found"
// @Failure		500			{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/security/blocked-artifacts/{entry_id} [get]
func getBlockedArtifactHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.BlockedArtifacts == nil {
			WriteError(c, http.StatusNotFound, CodeNotFound, "blocked artifact not found")
			return
		}
		e, err := deps.BlockedArtifacts.Get(c.Request.Context(), tenantID, c.Param("entry_id"))
		if errors.Is(err, blockindex.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "blocked artifact not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get blocked artifact")
			return
		}
		resp := toBlockedArtifactResponse(e)
		resp.References = referenceDetails(c.Request.Context(), deps, e)
		c.JSON(http.StatusOK, resp)
	}
}
