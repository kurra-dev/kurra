package nugethosted

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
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

// searchFilter is what a query asks of the versions it sees.
type searchFilter struct {
	prerelease  bool
	semver2     bool
	packageType string
}

func filterFromQuery(c *gin.Context) searchFilter {
	return searchFilter{
		prerelease:  strings.EqualFold(c.Query("prerelease"), "true"),
		semver2:     strings.HasPrefix(c.Query("semVerLevel"), "2."),
		packageType: c.Query("packageType"),
	}
}

func (f searchFilter) keep(v nugetpackage.NamedVersion) bool {
	if !f.prerelease && strings.Contains(v.VersionKey, "-") {
		return false
	}
	if !f.semver2 && v.IsSemVer2 {
		return false
	}
	if f.packageType != "" {
		for _, t := range v.Metadata.Types() {
			if strings.EqualFold(t.Name, f.packageType) {
				return true
			}
		}
		return false
	}
	return true
}

// matches groups the registry's matching versions by package, in id order,
// keeping the versions the filter allows, oldest first.
func (e *Handler) matches(c *gin.Context, reg registries.Registry, q string, f searchFilter) ([][]nugetpackage.NamedVersion, bool) {
	all, err := e.Store.Search(c.Request.Context(), reg.TenantID, reg.ID, q)
	if err != nil {
		lookupFailed(c, "search", err)
		return nil, false
	}
	byKey := map[string][]nugetpackage.NamedVersion{}
	var keys []string
	for _, v := range all {
		if !f.keep(v) {
			continue
		}
		if _, ok := byKey[v.Key]; !ok {
			keys = append(keys, v.Key)
		}
		byKey[v.Key] = append(byKey[v.Key], v)
	}
	sort.Strings(keys)
	out := make([][]nugetpackage.NamedVersion, len(keys))
	for i, k := range keys {
		group := byKey[k]
		sort.SliceStable(group, func(a, b int) bool { return nugetpackage.CompareKeys(group[a].VersionKey, group[b].VersionKey) < 0 })
		out[i] = group
	}
	return out, true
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
// paged by skip and take. Each result shows the newest version the query's
// prerelease and semVerLevel allow.
func (e *Handler) ServeSearch(c *gin.Context, reg registries.Registry, publicURL string) {
	groups, ok := e.matches(c, reg, c.Query("q"), filterFromQuery(c))
	if !ok {
		return
	}
	skip, take := paging(c)
	total := len(groups)
	groups = groups[min(skip, total):]
	groups = groups[:min(take, len(groups))]

	urls := newRegistrationURLs(publicURL, false)
	data := make([]searchResult, 0, len(groups))
	for _, group := range groups {
		latest := group[len(group)-1]
		md := latest.Metadata
		types := make([]searchPackageType, 0, len(md.Types()))
		for _, t := range md.Types() {
			types = append(types, searchPackageType{Name: t.Name})
		}
		result := searchResult{
			ID: urls.index(latest.Key), Type: "Package", Registration: urls.index(latest.Key),
			PackageID: latest.DisplayID, Version: latest.VersionKey,
			Description: md.Description, Summary: md.Summary, Title: md.Title,
			IconURL: md.IconURL, LicenseURL: md.LicenseURL, ProjectURL: md.ProjectURL,
			Tags: strings.Fields(md.Tags), Authors: splitList(md.Authors), Owners: splitList(md.Owners),
			PackageTypes: types,
		}
		for _, v := range group {
			result.Versions = append(result.Versions, searchVersion{Version: v.VersionKey, ID: urls.leaf(v.Key, v.VersionKey)})
		}
		data = append(data, result)
	}
	c.JSON(http.StatusOK, gin.H{"totalHits": total, "data": data})
}

// ServeAutocomplete serves the autocomplete service of the hosted registry
// reg: with id set, the listed versions of that package; otherwise the ids of
// the packages matching q. Both are paged by skip and take.
func (e *Handler) ServeAutocomplete(c *gin.Context, reg registries.Registry) {
	f := filterFromQuery(c)
	skip, take := paging(c)
	page := func(items []string) {
		total := len(items)
		items = items[min(skip, total):]
		items = items[:min(take, len(items))]
		c.JSON(http.StatusOK, gin.H{"totalHits": total, "data": items})
	}

	if id := c.Query("id"); id != "" {
		_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, id)
		switch {
		case errors.Is(err, nugetpackage.ErrNotFound):
			page([]string{})
			return
		case err != nil:
			lookupFailed(c, "autocomplete "+id, err)
			return
		}
		out := []string{}
		for _, v := range sortedVersions(versions) {
			if v.Listed && f.keep(nugetpackage.NamedVersion{Version: v}) {
				out = append(out, v.VersionKey)
			}
		}
		page(out)
		return
	}

	groups, ok := e.matches(c, reg, c.Query("q"), f)
	if !ok {
		return
	}
	ids := make([]string, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, group[0].DisplayID)
	}
	page(ids)
}
