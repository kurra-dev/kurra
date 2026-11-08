package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
)

// @Summary		Get every advisory of one row of this tenant's security advisories
// @Description	Requires the `governance:read` permission on `tenant_id`, like the list. The list carries at most the ten most severe advisories per row; this returns them all, most severe first, with the same fields and EPSS and KEV readings. The row is a version this tenant has cached (ecosystem, name, version), or a mirrored image (ecosystem docker, version its manifest digest). A version the tenant has not cached, or with nothing on file, is a 404.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	true	"Ecosystem"
// @Param			name		query	string	true	"Package or repository name"
// @Param			version		query	string	true	"Version, or an image's manifest digest"
// @Success		200	{object}	object{data=securityAdvisoryRow,meta=securityAdvisoryMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: ecosystem, name and version are required"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/security/advisories/row [get]
func securityAdvisoryRowHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystem, name, version := c.Query("ecosystem"), c.Query("name"), c.Query("version")
		if ecosystem == "" || name == "" || version == "" {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "ecosystem, name and version are required")
			return
		}
		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		principal.TenantID = tenantID

		var (
			row   securityAdvisoryRow
			found bool
			err   error
		)
		if ecosystem == imageEcosystem && deps.ImageAdvisories != nil {
			row, found, err = imageAdvisoryRow(ctx, deps, principal, name, version)
		} else {
			row, found, err = packageAdvisoryRow(ctx, deps, principal, ecosystem, name, version)
		}
		if err != nil {
			WriteInternalError(c, err, "get security advisory row")
			return
		}
		if !found {
			WriteError(c, http.StatusNotFound, CodeNotFound, "no advisories on file for this version")
			return
		}
		rows := []securityAdvisoryRow{row}
		var meta securityAdvisoryMeta
		enrichSecurityAdvisories(ctx, deps, rows, &meta)
		c.JSON(http.StatusOK, gin.H{"data": rows[0], "meta": meta})
	}
}

// imageAdvisoryRow is an evaluated image's row with every advisory.
func imageAdvisoryRow(ctx context.Context, deps Deps, principal auth.Principal, name, digest string) (securityAdvisoryRow, bool, error) {
	report, err := deps.ImageAdvisories.ImageVulnerabilities(ctx, principal, name, digest)
	if err != nil || !report.Checked {
		return securityAdvisoryRow{}, false, err
	}
	raw := advisory.ParseRawAdvisories(report.Advisories)
	if len(raw) == 0 {
		return securityAdvisoryRow{}, false, nil
	}
	return securityAdvisoryRow{
		Kind:          rowKindImage,
		Ecosystem:     imageEcosystem,
		Name:          name,
		Version:       digest,
		WorstSeverity: advisory.WorstSeverity(raw),
		AdvisoryCount: len(raw),
		Advisories:    sortedRowAdvisories(raw, 0),
		CheckedAt:     report.CheckedAt,
		Stale:         report.Stale,
		rawAdvisories: report.Advisories,
	}, true, nil
}

// packageAdvisoryRow is a cached version's row with every advisory. Advisory
// data is shared, so the tenant must have the version cached: otherwise this
// would tell it what another tenant fetched.
func packageAdvisoryRow(ctx context.Context, deps Deps, principal auth.Principal, ecosystem, name, version string) (securityAdvisoryRow, bool, error) {
	if deps.Advisory == nil || deps.Catalog == nil {
		return securityAdvisoryRow{}, false, nil
	}
	cached, err := hasCachedVersion(ctx, deps.Catalog, principal.TenantID, ecosystem, name, version)
	if err != nil || !cached {
		return securityAdvisoryRow{}, false, err
	}
	entry, ok, err := deps.Advisory.Store.Get(ctx, ecosystem, name, version)
	if err != nil || !ok {
		return securityAdvisoryRow{}, false, err
	}
	raw := advisory.ParseRawAdvisories(entry.Advisories)
	if len(raw) == 0 {
		return securityAdvisoryRow{}, false, nil
	}
	r := advisory.TenantAdvisoryRow{Ecosystem: ecosystem, Name: name, Version: version, Entry: entry}
	row := buildAdvisoryRow(ctx, deps, principal, r, decisionLicensedForOrg(ctx, deps, principal.OrganizationID))
	row.Advisories = sortedRowAdvisories(raw, 0)
	row.rawAdvisories = entry.Advisories
	return row, true, nil
}

// hasCachedVersion reports whether tenantID has a file of ecosystem/name at
// exactly version cached. The catalog matches a version filter by substring,
// so the pages are checked for an exact match.
func hasCachedVersion(ctx context.Context, cat catalog.Reader, tenantID, ecosystem, name, version string) (bool, error) {
	filter := catalog.ListFilter{Version: version, Limit: 200}
	for {
		page, err := cat.ListVersions(ctx, tenantID, ecosystem, name, filter)
		if err != nil {
			return false, err
		}
		for _, r := range page.Records {
			if r.Version == version {
				return true, nil
			}
		}
		if !page.HasMore || page.NextCursor == "" {
			return false, nil
		}
		filter.Cursor = page.NextCursor
	}
}
