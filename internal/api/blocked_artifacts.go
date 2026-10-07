package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/policy"
)

var (
	blockedArtifactGates = []string{
		policy.GateGovernance, policy.GateAdvisory, policy.GateAdvisoryUnavailable,
		policy.GateLicense, policy.GateReputation, policy.GateMinAge,
	}
	blockedArtifactStatuses  = []string{blockindex.StatusActive, blockindex.StatusResolved, blockindex.StatusExcepted}
	blockedArtifactDecisions = []string{policy.Quarantine.String(), policy.Block.String()}
)

type blockedArtifactResponse struct {
	ID        string `json:"id"`
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	Path      string `json:"path,omitempty"`
	// Gate is the check that refused the artifact.
	Gate           string     `json:"gate" enums:"governance,advisory,advisory_unavailable,license,reputation,min_age"`
	Decision       string     `json:"decision" enums:"quarantine,block"`
	Reasons        []string   `json:"reasons"`
	ReferenceIDs   []string   `json:"reference_ids"`
	FirstBlockedAt time.Time  `json:"first_blocked_at"`
	LastBlockedAt  time.Time  `json:"last_blocked_at"`
	BlockCount     int64      `json:"block_count"`
	Status         string     `json:"status" enums:"active,resolved,excepted"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
}

type blockedArtifactListResponse struct {
	Data []blockedArtifactResponse `json:"data"`
	Meta struct {
		Limit      int    `json:"limit"`
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor,omitempty"`
	} `json:"meta"`
}

func toBlockedArtifactResponse(e blockindex.Entry) blockedArtifactResponse {
	r := blockedArtifactResponse{
		ID: e.ID, Ecosystem: e.Ecosystem, Name: e.Name, Version: e.Version, Path: e.Path,
		Gate: e.Gate, Decision: e.Decision, Reasons: e.Reasons, ReferenceIDs: e.References,
		FirstBlockedAt: e.FirstBlockedAt.UTC(), LastBlockedAt: e.LastBlockedAt.UTC(),
		BlockCount: e.BlockCount, Status: e.Status, ResolvedAt: utcPtr(e.ResolvedAt),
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
// @Summary		List blocked and quarantined artifacts
// @Description	Requires `governance:read`. Every artifact a gate refused for this tenant (manual governance, advisory
// @Description	checks, license policy, typosquat reputation, minimum release age), including ones never cached because
// @Description	the refusal stopped the first pull. Newest refusal first. status, gate, decision and ecosystem each accept
// @Description	a comma-separated or repeated list; an unknown status, gate or decision is a 422. block_count counts
// @Description	refused pulls, recorded at most once a minute per artifact and gate.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path		string	true	"Tenant ID"
// @Param			status		query		string	false	"Statuses"	Enums(active,resolved,excepted)
// @Param			gate		query		string	false	"Gates"	Enums(governance,advisory,advisory_unavailable,license,reputation,min_age)
// @Param			decision	query		string	false	"Decisions"	Enums(quarantine,block)
// @Param			ecosystem	query		string	false	"Ecosystems"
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
		f := blockindex.Filter{Q: c.Query("q"), Cursor: c.Query("cursor")}
		var ok bool
		if f.Statuses, ok = parseListFilterValues(c, "status", blockedArtifactStatuses); !ok {
			return
		}
		if f.Gates, ok = parseListFilterValues(c, "gate", blockedArtifactGates); !ok {
			return
		}
		if f.Decisions, ok = parseListFilterValues(c, "decision", blockedArtifactDecisions); !ok {
			return
		}
		if f.Ecosystems, ok = parseListFilterValues(c, "ecosystem", nil); !ok {
			return
		}
		f.Limit = pagination.DefaultLimit
		if raw := c.Query("limit"); raw != "" {
			limit, err := strconv.Atoi(raw)
			if err != nil || limit < 1 {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid limit",
					FieldError{Field: "limit", Message: "must be a positive integer"})
				return
			}
			f.Limit = min(limit, pagination.MaxLimit)
		}

		var resp blockedArtifactListResponse
		resp.Data = []blockedArtifactResponse{}
		resp.Meta.Limit = f.Limit
		if deps.BlockedArtifacts == nil {
			c.JSON(http.StatusOK, resp)
			return
		}
		page, err := deps.BlockedArtifacts.List(c.Request.Context(), tenantID, f)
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
}

// getBlockedArtifactHandler returns one indexed refusal.
//
// @Summary		Get a blocked or quarantined artifact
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
		c.JSON(http.StatusOK, toBlockedArtifactResponse(e))
	}
}
