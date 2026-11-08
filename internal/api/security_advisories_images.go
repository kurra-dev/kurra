package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
)

// imageEcosystem is the ecosystem an image row belongs to.
const imageEcosystem = "docker"

// Row kinds of the security advisories list.
const (
	rowKindPackage = "package"
	rowKindImage   = "image"
)

// Cursor prefixes of the security advisories list. The image rows come first;
// a plain cursor is the package rows' own, so one issued before images were
// listed still reads the packages.
const (
	imageCursorPrefix = "img:"
	packagesFromStart = "pkg:"
)

// ImageAdvisorySource lists a tenant's container images whose packages have
// advisories, for the security advisories list: one row per image digest.
// An edition provides it; without one no images are listed.
type ImageAdvisorySource interface {
	// ListImageAdvisories lists principal.TenantID's images; principal is the
	// caller, whose organization decides whether rows carry a decision.
	ListImageAdvisories(ctx context.Context, principal auth.Principal, f ImageAdvisoryFilter) (ImageAdvisoryPage, error)
	// ImageVulnerabilities is one mirrored image's evaluation, for its detail
	// page.
	ImageVulnerabilities(ctx context.Context, principal auth.Principal, name, digest string) (ImageVulnerabilityReport, error)
}

// ImageVulnerabilityReport is one image's evaluation.
type ImageVulnerabilityReport struct {
	// Checked is false until the image's packages have been evaluated; Reason
	// then says why (no SBOM, still generating, queued).
	Checked bool
	Reason  string
	// Advisories are the image's vulnerabilities, in the advisory array shape
	// advisory.ParseRawAdvisories reads, each with the packages it affects.
	Advisories json.RawMessage
	CheckedAt  time.Time
	// Stale says a re-evaluation is queued; the advisories are the last ones.
	Stale bool
	// State is not_evaluated, pending, evaluated or stale. ReasonCode says why
	// for not_evaluated and pending: no_sbom, sbom_pending, sbom_failed or
	// queued. A source that leaves State empty is read from Checked and Stale.
	State      string
	ReasonCode string
	// Awaiting are the purls of the packages whose advisory data has not
	// finished syncing, so are not checked yet.
	Awaiting []string
	// Unevaluated are the packages that cannot be checked, by reason.
	Unevaluated []ImageUnevaluated
}

// ImageUnevaluated is the packages of an image that cannot be checked for
// one reason: Code (no_advisory_source, unmatchable, unknown_release,
// generic_binary, unparseable_version, unparseable_purl,
// covered_by_os_package) and what it is about (amzn, redhat, an OS package).
type ImageUnevaluated struct {
	Code   string
	Detail string
	Purls  []string
}

// imageEvaluation is where a mirrored image's evaluation stands, on its
// vulnerability status.
type imageEvaluation struct {
	// State is not_evaluated (nothing is known, never that the image is
	// clean), pending, evaluated, or stale (the advisory data changed and it
	// is being checked again; the advisories are the last results).
	State string `json:"state" enums:"not_evaluated,pending,evaluated,stale"`
	// Reason says why for not_evaluated and pending.
	Reason string `json:"reason,omitempty" enums:"no_sbom,sbom_pending,sbom_failed,queued"`
	// Awaiting are the purls of the packages not checked yet because their
	// advisory data is still syncing.
	Awaiting []string `json:"awaiting,omitempty"`
	// Unevaluated are the packages that cannot be checked, by reason, most
	// packages first.
	Unevaluated []imageUnevaluatedGroup `json:"unevaluated,omitempty"`
} //@name ImageEvaluation

type imageUnevaluatedGroup struct {
	Code   string   `json:"code" enums:"no_advisory_source,unmatchable,unknown_release,generic_binary,unparseable_version,unparseable_purl,covered_by_os_package"`
	Detail string   `json:"detail,omitempty"`
	Purls  []string `json:"purls"`
} //@name ImageUnevaluatedGroup

// evaluationOf is report's imageEvaluation.
func evaluationOf(report ImageVulnerabilityReport) *imageEvaluation {
	e := &imageEvaluation{State: report.State, Reason: report.ReasonCode, Awaiting: report.Awaiting}
	if e.State == "" {
		switch {
		case !report.Checked:
			e.State = "not_evaluated"
		case report.Stale:
			e.State = "stale"
		default:
			e.State = "evaluated"
		}
	}
	for _, u := range report.Unevaluated {
		e.Unevaluated = append(e.Unevaluated, imageUnevaluatedGroup(u))
	}
	return e
}

// imageVulnerabilitiesForDetail is a mirrored image manifest's vulnerability
// status: path is the manifest's, by digest. A manifest list has no SBOM of
// its own; its platform images are evaluated one by one.
func imageVulnerabilitiesForDetail(ctx context.Context, deps Deps, principal auth.Principal, name, path string) vulnerabilityStatus {
	digest, ok := strings.CutPrefix(path, "manifests/")
	if !ok || !strings.HasPrefix(digest, "sha256:") {
		return notCheckedVulnerabilityStatus("only an image manifest fetched by digest is checked")
	}
	report, err := deps.ImageAdvisories.ImageVulnerabilities(ctx, principal, name, digest)
	if err != nil {
		slog.WarnContext(ctx, "image vulnerability lookup failed", "name", name, "digest", digest, "err", err)
		return notCheckedVulnerabilityStatus("image advisory check temporarily unavailable")
	}
	if !report.Checked {
		status := notCheckedVulnerabilityStatus(report.Reason)
		status.Image = evaluationOf(report)
		return status
	}
	raw := advisory.ParseRawAdvisories(report.Advisories)
	details := make([]advisoryDetail, len(raw))
	for i, a := range raw {
		details[i] = advisoryDetail{
			ID: a.ID.String(), Title: a.Title, Severity: a.Severity, URL: a.URL,
			Packages: a.ImagePackages(),
			ids:      append([]string{a.ID.String()}, a.AliasIDs()...),
		}
	}
	checkedAt := report.CheckedAt
	status := vulnerabilityStatus{Status: "checked", CheckedAt: &checkedAt, Advisories: details, Image: evaluationOf(report)}
	if report.Stale {
		status.Reason = "the advisory data changed since this image was checked; it is being checked again, and these are the last results"
	}
	annotateVulnerabilities(ctx, deps, imageEcosystem, "", &status)
	return status
}

// ImageAdvisoryFilter narrows the image rows.
type ImageAdvisoryFilter struct {
	// MinSeverity keeps images with an advisory at or above it ("info" |
	// "low" | "moderate" | "high" | "critical"); "" keeps all.
	MinSeverity string
	// Decisions keeps images whose decision is one of them ("allow",
	// "block", "not_evaluated"); empty keeps all.
	Decisions []string
	// Cursor is the source's own, from ImageAdvisoryPage.NextCursor.
	Cursor string
	Limit  int
}

// ImageAdvisoryPage is one page of image rows.
type ImageAdvisoryPage struct {
	Rows       []ImageAdvisoryRow
	NextCursor string
	HasMore    bool
	// Total counts every image matching the filter, independent of the cursor.
	Total int
}

// ImageAdvisoryRow is one image digest whose packages have advisories.
type ImageAdvisoryRow struct {
	Name, Digest string
	// Advisories are the image's vulnerabilities, one per CVE where there is
	// one, in the advisory array shape advisory.ParseRawAdvisories reads.
	Advisories json.RawMessage
	// PackageCount is how many packages they affect, FixableCount how many
	// have a fixed release newer than the image's.
	PackageCount int
	FixableCount int
	CheckedAt    time.Time
	// Decision is "allow" or "block" when the organization is licensed for
	// advisory blocking, "" otherwise.
	Decision string
	// Stale says the advisory data changed since and a new evaluation is
	// queued; the advisories are the last evaluation's.
	Stale bool
}

// packagePager lists one page of package rows from a package cursor ("" for
// the first page) with the request's filters.
type packagePager func(cursor string, limit int) ([]securityAdvisoryRow, securityAdvisoryMeta, error)

// listWithImages is one page of the security advisories list: the image rows
// of src first, then the package rows packages lists. images is false when
// the request's ecosystem filter leaves images out.
func listWithImages(ctx context.Context, src ImageAdvisorySource, principal auth.Principal, f ImageAdvisoryFilter, cursor string, limit int, images bool, packages packagePager) ([]securityAdvisoryRow, securityAdvisoryMeta, error) {
	inner, inImages := strings.CutPrefix(cursor, imageCursorPrefix)
	if src == nil || !images {
		if inImages {
			cursor = "" // images are no longer listed: start on the packages
		}
		return packages(strings.TrimPrefix(cursor, packagesFromStart), limit)
	}
	if cursor != "" && !inImages {
		// Past the images: they are only counted.
		rows, meta, err := packages(strings.TrimPrefix(cursor, packagesFromStart), limit)
		if err != nil {
			return nil, securityAdvisoryMeta{}, err
		}
		f.Limit = 1
		page, err := src.ListImageAdvisories(ctx, principal, f)
		if err != nil {
			return nil, securityAdvisoryMeta{}, err
		}
		meta.Total = addTotal(page.Total, meta.Total)
		return rows, meta, nil
	}
	f.Cursor, f.Limit = inner, limit
	page, err := src.ListImageAdvisories(ctx, principal, f)
	if err != nil {
		return nil, securityAdvisoryMeta{}, err
	}
	rows := make([]securityAdvisoryRow, 0, len(page.Rows))
	for _, r := range page.Rows {
		rows = append(rows, imageRow(r))
	}
	if page.HasMore {
		// The package rows are only counted: the page is all images.
		_, pm, err := packages("", 1)
		if err != nil {
			return nil, securityAdvisoryMeta{}, err
		}
		return rows, securityAdvisoryMeta{NextCursor: imageCursorPrefix + page.NextCursor, HasMore: true, Total: addTotal(page.Total, pm.Total)}, nil
	}
	rest := max(limit-len(rows), 1)
	prows, pm, err := packages("", rest)
	if err != nil {
		return nil, securityAdvisoryMeta{}, err
	}
	meta := securityAdvisoryMeta{Total: addTotal(page.Total, pm.Total)}
	if len(rows) == limit {
		// Images filled the page: the packages, if any, start the next one.
		meta.HasMore = len(prows) > 0
		if meta.HasMore {
			meta.NextCursor = packagesFromStart
		}
		return rows, meta, nil
	}
	meta.HasMore, meta.NextCursor = pm.HasMore, pm.NextCursor
	return append(rows, prows...), meta, nil
}

func addTotal(images int, packages *int) *int {
	if packages == nil {
		return nil
	}
	t := images + *packages
	return &t
}

func imageRow(r ImageAdvisoryRow) securityAdvisoryRow {
	raw := advisory.ParseRawAdvisories(r.Advisories)
	row := securityAdvisoryRow{
		Kind:          rowKindImage,
		Ecosystem:     imageEcosystem,
		Name:          r.Name,
		Version:       r.Digest,
		WorstSeverity: advisory.WorstSeverity(raw),
		AdvisoryCount: len(raw),
		Advisories:    rowAdvisories(raw),
		CheckedAt:     r.CheckedAt,
		PackageCount:  &r.PackageCount,
		FixableCount:  &r.FixableCount,
		Stale:         r.Stale,
		rawAdvisories: r.Advisories,
	}
	if r.Decision != "" {
		d := r.Decision
		row.Decision = &d
	}
	return row
}
