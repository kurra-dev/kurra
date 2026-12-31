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
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxRowAdvisories bounds the per-row advisories list; advisory_count
// still reports the full number.
const maxRowAdvisories = 10

// Decision filter values: the three verdict decisions plus
// decisionNotEvaluated, for rows without a decision (org not licensed,
// or the governance check failed for that row).
const decisionNotEvaluated = "not_evaluated"

// maxDecisionScanRows bounds how many rows a decision-filtered request
// reads: decisions are computed in Go (Blocklist.Check), not SQL, so
// filtering means scanning.
const maxDecisionScanRows = 5000

// rowAdvisory is one advisory of a row, as cached from upstream.
type rowAdvisory struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	Severity string `json:"severity,omitempty"`
	// Aliases are the other ids the advisory is known by: the GHSA id
	// from its github.com/advisories URL and any CVE ids the source gave.
	Aliases []string `json:"aliases,omitempty"`
	// VulnerableVersions is the affected range as the source wrote it
	// (npm semver, e.g. ">=1.0.0 <1.11.1"); PatchedVersions the fixed
	// range when the source gives one (npm's bulk feed does not).
	VulnerableVersions string `json:"vulnerable_versions,omitempty"`
	PatchedVersions    string `json:"patched_versions,omitempty"`
	// CVSS carries the vector (the source of truth) and the score when
	// the source gave one; clients compute a v3 score from the vector.
	CVSS *rowCVSS `json:"cvss,omitempty"`
	// CWEs are the advisory's weakness ids ("CWE-79").
	CWEs []string `json:"cwes,omitempty"`
	// Published and Modified are RFC 3339 UTC, present only when the
	// source gave them (npm's bulk feed does not).
	Published string `json:"published,omitempty"`
	Modified  string `json:"modified,omitempty"`
	// EPSS is the exploit-likelihood reading of the advisory's CVE; omitted
	// when it has no CVE or none is scored.
	EPSS *exploitPrediction `json:"epss,omitempty"`
	// Packages are, on an image row, the packages inside the image the
	// advisory affects and the releases that fix them.
	Packages []advisory.ImagePackage `json:"packages,omitempty"`
} //@name SecurityAdvisoryItem

// rowCVSS is one advisory's CVSS vector. Version is "2.0", "3.0",
// "3.1" or "4.0" (read from the vector prefix).
type rowCVSS struct {
	Version string   `json:"version,omitempty"`
	Vector  string   `json:"vector,omitempty"`
	Score   *float64 `json:"score,omitempty"`
} //@name SecurityAdvisoryCVSS

// securityAdvisoryRow is one row of the security advisories list: npm
// advisories from npm's advisory API, every other indexed ecosystem's from
// OSV data.
type securityAdvisoryRow struct {
	// Kind is "package" for a cached package version, "image" for a
	// container image digest whose packages have advisories; an image's
	// version is its manifest digest.
	Kind          string `json:"kind"`
	Ecosystem     string `json:"ecosystem"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	WorstSeverity string `json:"worst_severity"`
	AdvisoryCount int    `json:"advisory_count"`
	// Advisories lists up to 10 of the row's advisories (id, title, url,
	// severity), worst severity first; advisory_count above the list
	// length means it was truncated.
	Advisories []rowAdvisory `json:"advisories"`
	// CheckedAt is always present: every row returned here has actually
	// been checked for advisories.
	CheckedAt time.Time `json:"checked_at"`
	// Decision is omitted when the caller's organization isn't licensed
	// for advisory blocking, meaning "not evaluated," distinct from
	// an explicit "allow," and never a silent allow. When present, it
	// reflects the same governance decision returned in an artifact's
	// detail view for this exact (ecosystem, name, version), so a manual
	// override is honored here too.
	Decision *string `json:"decision,omitempty"`
	// WorstEPSS is the highest-probability EPSS reading among all of the
	// row's advisories, not only the listed ones; omitted when none is scored.
	WorstEPSS *exploitPrediction `json:"worst_epss,omitempty"`
	// WorstKEV is the most significant KEV entry among all of the row's
	// advisories, KEVCount how many of them have one and KEVRansomware whether
	// any entry is linked to ransomware; all omitted when the catalogue was
	// unavailable or no advisory resolved to a CVE.
	WorstKEV      *knownExploited `json:"worst_kev,omitempty"`
	KEVCount      *int            `json:"kev_count,omitempty"`
	KEVRansomware *bool           `json:"kev_ransomware,omitempty"`

	// PackageCount and FixableCount are an image's: how many of its packages
	// the advisories affect, and how many have a fixed release newer than
	// the image's. Stale says the advisory data changed since the image was
	// evaluated and a new evaluation is queued. Omitted on package rows.
	PackageCount *int `json:"package_count,omitempty"`
	FixableCount *int `json:"fixable_count,omitempty"`
	Stale        bool `json:"stale,omitempty"`

	// rawAdvisories is the cached advisory array, kept on an emitted row only
	// so the response-wide EPSS pass can read every advisory, not just the
	// listed ones. enrichSecurityAdvisories clears it.
	rawAdvisories json.RawMessage
} //@name SecurityAdvisory

// securityAdvisoryMeta is paginationMeta plus the optional total.
type securityAdvisoryMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	// Total counts every row matching the filters, independent of the
	// cursor. Omitted when it could not be computed (a decision-filtered
	// scan beyond 5000 rows).
	Total *int `json:"total,omitempty"`
	// MultiFilter is always true: this server honours repeated or
	// comma-separated ecosystem and decision params (IN semantics). A
	// client that sends several but doesn't see it is talking to an
	// older server, which reads only one value of each.
	MultiFilter bool `json:"multi_filter"`
	// EPSSAsOf is the date of the EPSS scores in use and EPSSSyncedAt when
	// they were last confirmed current; both omitted until a score has loaded.
	EPSSAsOf     *string    `json:"epss_as_of,omitempty"`
	EPSSSyncedAt *time.Time `json:"epss_synced_at,omitempty"`
	// OSVCheckedAt is the newest OSV sync activity among the ecosystems of the
	// rows returned; omitted when none is known.
	OSVCheckedAt *time.Time `json:"osv_checked_at,omitempty"`
	// KnownAdvisories is how many live OSV advisories kurra holds across every
	// ecosystem; omitted when it cannot be read.
	KnownAdvisories *int `json:"known_advisories,omitempty"`
	// KEVAsOf and KEVSyncedAt describe the CISA catalogue in use; both omitted
	// when it is unavailable.
	KEVAsOf     *string    `json:"kev_as_of,omitempty"`
	KEVSyncedAt *time.Time `json:"kev_synced_at,omitempty"`
} //@name SecurityAdvisoryMeta

func validAdvisoryDecisionFilter(v string) bool {
	switch v {
	case "allow", "block", decisionNotEvaluated:
		return true
	}
	return false
}

// maxFilterValues caps how many values one multi-value filter may carry.
const maxFilterValues = 20

var ecosystemFilterPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// advisoryQueryList reads a repeatable and/or comma-separated query
// param (?k=a&k=b or ?k=a,b), trimmed, empty values dropped, duplicates
// collapsed, order kept.
func advisoryQueryList(c *gin.Context, key string) []string {
	var out []string
	for _, raw := range c.QueryArray(key) {
		for _, v := range strings.Split(raw, ",") {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// parseAdvisoryFilters reads the ecosystem and decision multi-value
// filters. On a bad value it writes a 422 naming the field and the value
// and returns ok=false.
func parseAdvisoryFilters(c *gin.Context) (ecosystems, decisions []string, ok bool) {
	ecosystems = advisoryQueryList(c, "ecosystem")
	decisions = advisoryQueryList(c, "decision")
	reject := func(field, msg string) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "invalid query parameter",
			FieldError{Field: field, Message: msg})
	}
	if len(ecosystems) > maxFilterValues {
		reject("ecosystem", "at most "+strconv.Itoa(maxFilterValues)+" values")
		return nil, nil, false
	}
	if len(decisions) > maxFilterValues {
		reject("decision", "at most "+strconv.Itoa(maxFilterValues)+" values")
		return nil, nil, false
	}
	for _, e := range ecosystems {
		if !ecosystemFilterPattern.MatchString(e) {
			reject("ecosystem", "invalid value "+strconv.Quote(e)+": must be lowercase letters, digits, - or _")
			return nil, nil, false
		}
	}
	for _, d := range decisions {
		if !validAdvisoryDecisionFilter(d) {
			reject("decision", "invalid value "+strconv.Quote(d)+": must be one of allow, block, not_evaluated")
			return nil, nil, false
		}
	}
	return ecosystems, decisions, true
}

// @Summary		List this tenant's cached packages with known advisories
// @Description	Requires the `governance:read` permission on `tenant_id` (held by the `admin`, `security_manager` and `auditor` roles), the same permission GET .../security/advisory-verdicts uses. Returns every (ecosystem, name, version) this tenant currently has cached that also has one or more advisories on file; this data is available regardless of license tier. decision is only populated when the organization is licensed for advisory blocking.
// @Description	The `decision` filter is evaluated in Go per row (not SQL), so it reads at most 5000 rows per request; paging stays correct (a page may be short only when that bound is hit, with has_more true) and meta.total is omitted past the bound. Without the filter meta.total is always present.
// @Tags			security
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path	string	true	"Tenant ID"
// @Param			ecosystem		query	[]string	false	"Filter by ecosystem; repeatable or comma-separated (IN semantics, max 20 values)"	collectionFormat(multi)
// @Param			min_severity	query	string	false	"Minimum severity floor: info|low|moderate|high|critical"
// @Param			decision		query	[]string	false	"Filter by decision: allow|block|not_evaluated (rows without a decision); repeatable or comma-separated (IN semantics, max 20 values)"	collectionFormat(multi)
// @Param			cursor			query	string	false	"Opaque pagination cursor from a previous page's meta.next_cursor"
// @Param			limit			query	int		false	"Page size"
// @Success		200	{object}	object{data=[]securityAdvisoryRow,meta=securityAdvisoryMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: names the field (ecosystem or decision) and the bad value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/security/advisories [get]
func listSecurityAdvisoriesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ecosystems, decisionFilter, ok := parseAdvisoryFilters(c)
		if !ok {
			return
		}
		if deps.Advisory == nil {
			zero := 0
			c.JSON(http.StatusOK, gin.H{"data": []securityAdvisoryRow{}, "meta": securityAdvisoryMeta{Total: &zero, MultiFilter: true}})
			return
		}

		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := advisory.TenantAdvisoryFilter{
			MinSeverity: c.Query("min_severity"),
			Cursor:      c.Query("cursor"),
			Limit:       limit,
			WithTotal:   true,
		}
		// One value stays the singular field, so single-value requests
		// reach the store exactly as before.
		switch len(ecosystems) {
		case 0:
		case 1:
			filter.Ecosystem = ecosystems[0]
		default:
			filter.Ecosystems = ecosystems
		}

		ctx := c.Request.Context()
		principal := PrincipalFrom(c)
		licensed := decisionLicensedForOrg(ctx, deps, principal.OrganizationID)

		packages := func(cursor string, limit int) ([]securityAdvisoryRow, securityAdvisoryMeta, error) {
			f := filter
			f.Cursor, f.Limit = cursor, limit
			switch {
			case len(decisionFilter) == 0:
				return listAdvisoryPage(ctx, deps, principal, tenantID, f, licensed)
			case !licensed && slices.Contains(decisionFilter, decisionNotEvaluated):
				// Every row lacks a decision: same as no filter.
				return listAdvisoryPage(ctx, deps, principal, tenantID, f, licensed)
			case !licensed:
				// Nothing has a decision to match.
				zero := 0
				return []securityAdvisoryRow{}, securityAdvisoryMeta{Total: &zero}, nil
			default:
				return listAdvisoryPageByDecision(ctx, deps, principal, tenantID, f, decisionFilter)
			}
		}
		withImages := len(ecosystems) == 0 || slices.Contains(ecosystems, imageEcosystem)
		images := ImageAdvisoryFilter{MinSeverity: filter.MinSeverity, Decisions: decisionFilter}
		pageLimit := pagination.BoundLimit(limit, pagination.DefaultLimit, pagination.MaxLimit)
		listed := principal
		listed.TenantID = tenantID
		rows, meta, err := listWithImages(ctx, deps.ImageAdvisories, listed, images, filter.Cursor, pageLimit, withImages, packages)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list security advisories")
			return
		}
		meta.MultiFilter = true
		meta.KnownAdvisories = knownAdvisories(ctx, deps)
		enrichSecurityAdvisories(ctx, deps, rows, &meta)
		c.JSON(http.StatusOK, gin.H{"data": rows, "meta": meta})
	}
}

func buildAdvisoryRow(ctx context.Context, deps Deps, principal auth.Principal, r advisory.TenantAdvisoryRow, licensed bool) securityAdvisoryRow {
	raw := advisory.ParseRawAdvisories(r.Entry.Advisories)
	row := securityAdvisoryRow{
		Kind:          rowKindPackage,
		Ecosystem:     r.Ecosystem,
		Name:          r.Name,
		Version:       r.Version,
		WorstSeverity: advisory.WorstSeverity(raw),
		AdvisoryCount: len(raw),
		Advisories:    rowAdvisories(raw),
		CheckedAt:     r.Entry.CheckedAt,
	}
	if licensed {
		row.Decision = decisionForRow(ctx, deps, principal, r)
	}
	return row
}

// rowAdvisories returns up to maxRowAdvisories advisories, most severe
// first (stable, so ties keep upstream order).
func rowAdvisories(raw []advisory.RawAdvisory) []rowAdvisory {
	return sortedRowAdvisories(raw, maxRowAdvisories)
}

// sortedRowAdvisories returns raw most severe first, at most limit of them;
// 0 keeps all.
func sortedRowAdvisories(raw []advisory.RawAdvisory, limit int) []rowAdvisory {
	sorted := slices.Clone(raw)
	slices.SortStableFunc(sorted, func(a, b advisory.RawAdvisory) int {
		return advisory.SeverityRank(b.Severity) - advisory.SeverityRank(a.Severity)
	})
	if limit > 0 && len(sorted) > limit {
		sorted = sorted[:limit]
	}
	out := make([]rowAdvisory, len(sorted))
	for i, a := range sorted {
		out[i] = rowAdvisory{
			ID: a.ID.String(), Title: a.Title, URL: a.URL, Severity: a.Severity,
			Aliases:            a.AliasIDs(),
			VulnerableVersions: a.VulnerableRange(),
			PatchedVersions:    a.PatchedRange(),
			CWEs:               a.CWEs(),
			Published:          a.PublishedAt(),
			Modified:           a.ModifiedAt(),
			Packages:           a.ImagePackages(),
		}
		if c := a.CVSSInfo(); c != nil {
			out[i].CVSS = &rowCVSS{Version: c.Version, Vector: c.Vector, Score: c.Score}
		}
	}
	return out
}

func listAdvisoryPage(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, filter advisory.TenantAdvisoryFilter, licensed bool) ([]securityAdvisoryRow, securityAdvisoryMeta, error) {
	page, err := deps.Advisory.Store.ListForTenant(ctx, tenantID, filter)
	if err != nil {
		return nil, securityAdvisoryMeta{}, err
	}
	rows := make([]securityAdvisoryRow, len(page.Rows))
	for i, r := range page.Rows {
		rows[i] = buildAdvisoryRow(ctx, deps, principal, r, licensed)
		rows[i].rawAdvisories = r.Entry.Advisories
	}
	return rows, securityAdvisoryMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, Total: page.Total}, nil
}

func rowDecision(row securityAdvisoryRow) string {
	if row.Decision == nil {
		return decisionNotEvaluated
	}
	return *row.Decision
}

// listAdvisoryPageByDecision filters by decision, which only exists
// after Blocklist.Check, so it walks the store's own keyset pages: the
// requested page from the cursor (stopping at limit+1 matches), then a
// scan from the start for meta.total. Decisions are memoized so no row
// is checked twice. Both walks stop at maxDecisionScanRows.
func listAdvisoryPageByDecision(ctx context.Context, deps Deps, principal auth.Principal, tenantID string, filter advisory.TenantAdvisoryFilter, want []string) ([]securityAdvisoryRow, securityAdvisoryMeta, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)
	memo := map[[3]string]securityAdvisoryRow{}

	// walk calls visit for each row from cursor on; visit returns false to stop.
	walk := func(cursor string, visit func(r advisory.TenantAdvisoryRow, row securityAdvisoryRow) bool) (exhausted bool, err error) {
		f := filter
		f.WithTotal = false
		f.Limit = pagination.MaxLimit
		f.Cursor = cursor
		scanned := 0
		for {
			page, err := deps.Advisory.Store.ListForTenant(ctx, tenantID, f)
			if err != nil {
				return false, err
			}
			for _, r := range page.Rows {
				key := [3]string{r.Ecosystem, r.Name, r.Version}
				row, ok := memo[key]
				if !ok {
					row = buildAdvisoryRow(ctx, deps, principal, r, true)
					memo[key] = row
				}
				scanned++
				if !visit(r, row) {
					return false, nil
				}
				if scanned >= maxDecisionScanRows {
					return false, nil
				}
			}
			if !page.HasMore || page.NextCursor == "" {
				return true, nil
			}
			f.Cursor = page.NextCursor
		}
	}

	var (
		out        []securityAdvisoryRow
		lastScan   advisory.TenantAdvisoryRow
		hasMore    bool
		nextCursor string
	)
	exhausted, err := walk(filter.Cursor, func(r advisory.TenantAdvisoryRow, row securityAdvisoryRow) bool {
		if !slices.Contains(want, rowDecision(row)) {
			lastScan = r
			return true
		}
		if len(out) == limit {
			hasMore = true
			return false
		}
		// Only an emitted row keeps its raw advisories; the memo holds up to
		// maxDecisionScanRows rows.
		row.rawAdvisories = r.Entry.Advisories
		out = append(out, row)
		lastScan = r
		return true
	})
	if err != nil {
		return nil, securityAdvisoryMeta{}, err
	}
	switch {
	case hasMore && len(out) > 0:
		last := out[len(out)-1]
		nextCursor = pagination.Encode(last.Name, last.Version)
	case !exhausted:
		// Scan bound hit before the list ended: the page may be short;
		// resume after the last row looked at.
		hasMore = true
		nextCursor = pagination.Encode(lastScan.Name, lastScan.Version)
	}

	meta := securityAdvisoryMeta{NextCursor: nextCursor, HasMore: hasMore}
	total := 0
	totalExhausted, err := walk("", func(_ advisory.TenantAdvisoryRow, row securityAdvisoryRow) bool {
		if slices.Contains(want, rowDecision(row)) {
			total++
		}
		return true
	})
	if err != nil {
		return nil, securityAdvisoryMeta{}, err
	}
	if totalExhausted {
		meta.Total = &total
	}
	if out == nil {
		out = []securityAdvisoryRow{}
	}
	return out, meta, nil
}

// decisionLicensedForOrg reports whether orgID is licensed for
// advisory_block — checked once per request, not once per row,
// since it's the same answer for every row a single list call returns.
// false whenever Deps.Blocklist/Deps.Entitlement aren't configured at
// all (an OSS build), same as an explicit unlicensed answer.
func decisionLicensedForOrg(ctx context.Context, deps Deps, orgID string) bool {
	if deps.Blocklist == nil || deps.Entitlement == nil {
		return false
	}
	licensed, err := deps.Entitlement.HasFeature(ctx, orgID, entitlement.FeatureAdvisoryBlock)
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
