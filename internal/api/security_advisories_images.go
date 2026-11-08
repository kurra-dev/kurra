package api

import (
	"context"
	"encoding/json"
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
