// security_advisories.go implements the tenant-wide "Security
// advisories" list — every (ecosystem, name, version) this tenant
// currently has cached that also has 1+ known npm advisory on file. See
// the security advisories UI design.
//
// Unlike lookupArtifactHandler's per-artifact Vulnerabilities field, the
// underlying read (advisory.Store.ListForTenant) is OSS-tier and
// ungated — raw advisory data has no kurra-side judgment or per-tenant
// cost to compute. Only this response's Decision field is
// enterprise-gated, via the same nil-field-when-unlicensed pattern
// artifactDetail.Reputation already uses, rather than locking the whole
// route behind EnterprisePanel.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registry"
)

// securityAdvisoryRow is one row of the Security advisories list.
// Ecosystem is carried explicitly (not hardcoded to "npm") even though
// npm is the only ecosystem with any data today — same forward-
// compatible shape AttestationStatus already used before Terraform's
// later addition.
type securityAdvisoryRow struct {
	Ecosystem     string `json:"ecosystem"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	WorstSeverity string `json:"worst_severity"`
	AdvisoryCount int    `json:"advisory_count"`
	// CheckedAt is a plain time.Time, not a pointer — always set
	// (ListForTenant only ever returns rows that were actually checked),
	// unlike vulnerabilityStatus.CheckedAt's optional pointer.
	CheckedAt time.Time `json:"checked_at"`
	// Decision is nil when the caller's organization isn't licensed for
	// advisory_quarantine (or Deps.Blocklist itself isn't configured) —
	// "not evaluated," distinct from an explicit "allow" — never a
	// silent allow. Set from the same Deps.Blocklist.Check verdict
	// artifactDetail.Governance already reflects for this exact
	// (ecosystem, name, version), so a manual override still wins here
	// too. See listSecurityAdvisoriesHandler.
	Decision *string `json:"decision,omitempty"`
}

// @Summary		List this tenant's cached packages with known advisories
// @Description	Requires RoleSecurityManager (or RoleAdmin) on tenant_id — same governance:read permission GET .../security/advisory-quarantine already uses (same "why is this artifact flagged" admin persona). Every (ecosystem, name, version) this tenant currently has cached that also has 1+ advisory on file — raw advisory data, ungated by license. decision is only populated for an organization licensed for advisory_quarantine.
// @Tags			admin
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			ecosystem		query	string	false	"Filter by ecosystem (today, only \"npm\" has any data)"
// @Param			min_severity	query	string	false	"Minimum severity floor: info|low|moderate|high|critical"
// @Param			cursor			query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit			query	int		false	"Page size"
// @Success		200	{object}	object{data=[]securityAdvisoryRow,meta=paginationMeta}
// @Failure		400	{object}	APIError	"bad_request: invalid cursor"
// @Failure		500	{object}	APIError	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/security/advisories [get]
func listSecurityAdvisoriesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.Advisory == nil {
			c.JSON(http.StatusOK, gin.H{"data": []securityAdvisoryRow{}, "meta": paginationMeta{}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := advisory.TenantAdvisoryFilter{
			Ecosystem:   c.Query("ecosystem"),
			MinSeverity: c.Query("min_severity"),
			Cursor:      c.Query("cursor"),
			Limit:       limit,
		}

		ctx := c.Request.Context()
		page, err := deps.Advisory.Store.ListForTenant(ctx, tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list security advisories")
			return
		}

		principal := PrincipalFrom(c)
		licensed := decisionLicensedForOrg(ctx, deps, principal.OrganizationID)

		rows := make([]securityAdvisoryRow, len(page.Rows))
		for i, r := range page.Rows {
			raw := advisory.ParseRawAdvisories(r.Entry.Advisories)
			rows[i] = securityAdvisoryRow{
				Ecosystem:     r.Ecosystem,
				Name:          r.Name,
				Version:       r.Version,
				WorstSeverity: advisory.WorstSeverity(raw),
				AdvisoryCount: len(raw),
				CheckedAt:     r.Entry.CheckedAt,
			}
			if licensed {
				rows[i].Decision = decisionForRow(ctx, deps, principal, r)
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"data": rows,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// decisionLicensedForOrg reports whether orgID is licensed for
// advisory_quarantine — checked once per request, not once per row,
// since it's the same answer for every row a single list call returns.
// false whenever Deps.Blocklist/Deps.Entitlement aren't configured at
// all (an OSS build), same as an explicit unlicensed answer.
func decisionLicensedForOrg(ctx context.Context, deps Deps, orgID string) bool {
	if deps.Blocklist == nil || deps.Entitlement == nil {
		return false
	}
	licensed, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAdvisoryQuarantine)
	if err != nil {
		slog.WarnContext(ctx, "security advisories: entitlement lookup failed", "org_id", orgID, "err", err)
		return false
	}
	return licensed
}

// decisionForRow resolves r's current governance decision via the same
// Deps.Blocklist.Check verdict artifactDetail.Governance already
// reflects — a manual override still wins here too. nil on error: one
// row's governance check failing must never fail the whole page.
func decisionForRow(ctx context.Context, deps Deps, principal auth.Principal, r advisory.TenantAdvisoryRow) *string {
	art := registry.Artifact{Ecosystem: r.Ecosystem, Name: r.Name, Version: r.Version}
	verdict, err := deps.Blocklist.Check(ctx, principal, art)
	if err != nil {
		slog.WarnContext(ctx, "security advisories: governance check failed", "ecosystem", r.Ecosystem, "name", r.Name, "version", r.Version, "err", err)
		return nil
	}
	decision := verdict.Decision.String()
	return &decision
}
