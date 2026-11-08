package nugethosted

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Search paging bounds, the same ones nuget.org applies.
const (
	defaultTake = 20
	maxTake     = 1000
	maxSkip     = 3000
)

type searchVersion struct {
	Version   string `json:"version"`
	Downloads int    `json:"downloads"`
	ID        string `json:"@id"`
}

type searchPackageType struct {
	Name string `json:"name"`
}

type searchResult struct {
	ID             string              `json:"@id"`
	Type           string              `json:"@type"`
	Registration   string              `json:"registration"`
	PackageID      string              `json:"id"`
	Version        string              `json:"version"`
	Description    string              `json:"description"`
	Summary        string              `json:"summary,omitempty"`
	Title          string              `json:"title,omitempty"`
	IconURL        string              `json:"iconUrl,omitempty"`
	LicenseURL     string              `json:"licenseUrl,omitempty"`
	ProjectURL     string              `json:"projectUrl,omitempty"`
	Tags           []string            `json:"tags"`
	Authors        []string            `json:"authors"`
	Owners         []string            `json:"owners"`
	TotalDownloads int                 `json:"totalDownloads"`
	Verified       bool                `json:"verified"`
	PackageTypes   []searchPackageType `json:"packageTypes"`
	Versions       []searchVersion     `json:"versions"`
}

// paging reads skip and take, clamped to the bounds.
func paging(c *gin.Context) (skip, take int) {
	skip, take = 0, defaultTake
	if n, err := strconv.Atoi(c.Query("skip")); err == nil && n > 0 {
		skip = min(n, maxSkip)
	}
	if n, err := strconv.Atoi(c.Query("take")); err == nil && n > 0 {
		take = min(n, maxTake)
	}
	return skip, take
}

// searchQuery is the query of a search or autocomplete request: its words,
// filters and page.
func searchQuery(c *gin.Context) nugetpackage.SearchQuery {
	skip, take := paging(c)
	return nugetpackage.SearchQuery{
		Q:           c.Query("q"),
		Prerelease:  strings.EqualFold(c.Query("prerelease"), "true"),
		SemVer2:     strings.HasPrefix(c.Query("semVerLevel"), "2."),
		PackageType: c.Query("packageType"),
		Skip:        skip,
		Take:        take,
	}
}

func splitList(s string) []string {
	out := []string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// ServeSearch serves the search service of the hosted registry reg: the
// packages with a listed version matching q (all of them when q is empty),
// paged by skip and take, which the store applies so that a request reads
// one page whatever the size of the registry. Each result shows the newest
// version the query's prerelease and semVerLevel allow.
func (e *Handler) ServeSearch(c *gin.Context, reg registries.Registry, publicURL string) {
	page, err := e.Store.Search(c.Request.Context(), reg.TenantID, reg.ID, searchQuery(c))
	if err != nil {
		lookupFailed(c, "search", err)
		return
	}
	urls := newRegistrationURLs(publicURL, false)
	blocked := e.searchBlocks(c, reg)
	data := make([]searchResult, 0, len(page.Hits))
	total := page.Total
	for _, hit := range page.Hits {
		latest := hit.Latest.VersionKey
		versions := hit.Versions
		if blocked != nil {
			versions = slices.DeleteFunc(slices.Clone(versions), func(v string) bool { return blocked(hit.Key, v) })
			if len(versions) == 0 {
				total--
				continue
			}
			if blocked(hit.Key, latest) {
				latest = versions[len(versions)-1]
			}
		}
		md := hit.Latest.Metadata
		types := make([]searchPackageType, 0, len(md.Types()))
		for _, t := range md.Types() {
			types = append(types, searchPackageType{Name: t.Name})
		}
		result := searchResult{
			ID: urls.index(hit.Key), Type: "Package", Registration: urls.index(hit.Key),
			PackageID: hit.DisplayID, Version: latest,
			Description: md.Description, Summary: md.Summary, Title: md.Title,
			IconURL: md.IconURL, LicenseURL: md.LicenseURL, ProjectURL: md.ProjectURL,
			Tags: strings.Fields(md.Tags), Authors: splitList(md.Authors), Owners: splitList(md.Owners),
			PackageTypes: types,
			Versions:     make([]searchVersion, 0, len(versions)),
		}
		for _, v := range versions {
			result.Versions = append(result.Versions, searchVersion{Version: v, ID: urls.leaf(hit.Key, v)})
		}
		data = append(data, result)
	}
	c.JSON(http.StatusOK, gin.H{"totalHits": total, "data": data})
}

// searchBlocks reports, for a search page, whether the governance blocklist
// blocks a package's version: a blocked version is left out of a result,
// which then shows the newest version left, and a package with none left is
// dropped. nil when nothing can be blocked; a blocklist that cannot answer
// leaves the page as it is, and the downloads still refuse.
func (e *Handler) searchBlocks(c *gin.Context, reg registries.Registry) func(idKey, version string) bool {
	if !e.Gateway.HasBlocklist() {
		return nil
	}
	blocks, err := e.Gateway.HostedBlocks(c.Request.Context(), api.PrincipalFrom(c), string(reg.Ecosystem), true)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "nuget search: the blocklist could not judge the page; serving it unmarked", "registry_id", reg.ID, "err", err)
		return nil
	}
	if blocks == nil {
		return nil
	}
	return func(idKey, version string) bool {
		_, b := blocks.Blocked(idKey, version)
		return b
	}
}

// ServeAutocomplete serves the autocomplete service of the hosted registry
// reg: with id set, the listed versions of that package; otherwise the ids of
// the packages matching q. Both are paged by skip and take.
func (e *Handler) ServeAutocomplete(c *gin.Context, reg registries.Registry) {
	q := searchQuery(c)
	if id := c.Query("id"); id != "" {
		page := func(items []string) {
			total := len(items)
			items = items[min(q.Skip, total):]
			items = items[:min(q.Take, len(items))]
			c.JSON(http.StatusOK, gin.H{"totalHits": total, "data": items})
		}
		_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, id)
		switch {
		case errors.Is(err, nugetpackage.ErrNotFound):
			page([]string{})
			return
		case err != nil:
			lookupFailed(c, "autocomplete "+id, err)
			return
		}
		var blocked func(string) string
		if e.Gateway.HasBlocklist() {
			keys := make([]string, 0, len(versions))
			for _, v := range versions {
				keys = append(keys, v.VersionKey)
			}
			blocked, _ = api.HostedListingMarks(c.Request.Context(), e.Gateway, api.PrincipalFrom(c), registry.Artifact{Ecosystem: string(reg.Ecosystem), Name: nugetpackage.IDKey(id)}, keys)
		}
		out := []string{}
		for _, v := range sortedVersions(versions) {
			if v.Listed && q.Keeps(v) && (blocked == nil || blocked(v.VersionKey) == "") {
				out = append(out, v.VersionKey)
			}
		}
		page(out)
		return
	}

	q.IDsOnly = true
	page, err := e.Store.Search(c.Request.Context(), reg.TenantID, reg.ID, q)
	if err != nil {
		lookupFailed(c, "search", err)
		return
	}
	ids := make([]string, 0, len(page.Hits))
	for _, hit := range page.Hits {
		ids = append(ids, hit.DisplayID)
	}
	c.JSON(http.StatusOK, gin.H{"totalHits": page.Total, "data": ids})
}
