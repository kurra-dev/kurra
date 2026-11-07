package nugethosted

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Registration pages: nuget.org inlines every version in the index below
// inlineLimit versions and otherwise splits them into pages of pageSize that
// the client fetches one by one.
// https://learn.microsoft.com/nuget/api/registration-base-url-resource
const (
	inlineLimit = 128
	pageSize    = 64
)

// unlistedPublished is the published time nuget.org reports for an unlisted
// version.
const unlistedPublished = "1900-01-01T00:00:00+00:00"

// registrationURLs builds the URLs of one hive of a registry.
type registrationURLs struct {
	hive string // .../v3/registration/ or .../v3/registration-semver2/
	flat string // .../v3-flatcontainer/
}

func (u registrationURLs) index(idKey string) string { return u.hive + idKey + "/index.json" }
func (u registrationURLs) page(idKey, lower, upper string) string {
	return u.hive + idKey + "/page/" + lower + "/" + upper + ".json"
}
func (u registrationURLs) leaf(idKey, versionKey string) string {
	return u.hive + idKey + "/" + versionKey + ".json"
}
func (u registrationURLs) content(idKey, versionKey string) string {
	return u.flat + idKey + "/" + versionKey + "/" + idKey + "." + versionKey + ".nupkg"
}

func newRegistrationURLs(publicURL string, semver2 bool) registrationURLs {
	hive := publicURL + "/v3/registration/"
	if semver2 {
		hive = publicURL + "/v3/registration-semver2/"
	}
	return registrationURLs{hive: hive, flat: publicURL + "/v3-flatcontainer/"}
}

type catalogDependency struct {
	ID           string `json:"@id"`
	Type         string `json:"@type"`
	DependencyID string `json:"id"`
	Range        string `json:"range,omitempty"`
	Registration string `json:"registration"`
}

type catalogDependencyGroup struct {
	ID              string              `json:"@id"`
	Type            string              `json:"@type"`
	TargetFramework string              `json:"targetFramework,omitempty"`
	Dependencies    []catalogDependency `json:"dependencies,omitempty"`
}

// registrationDeprecation is a deprecated version's deprecation object.
// https://learn.microsoft.com/nuget/api/registration-base-url-resource#package-deprecation
type registrationDeprecation struct {
	ID        string                 `json:"@id"`
	Type      string                 `json:"@type"`
	Message   string                 `json:"message,omitempty"`
	Reasons   []string               `json:"reasons"`
	Alternate *registrationAlternate `json:"alternatePackage,omitempty"`
}

// registrationAlternate is the package a deprecation points to instead.
type registrationAlternate struct {
	ID        string `json:"@id"`
	Type      string `json:"@type"`
	PackageID string `json:"id"`
	Range     string `json:"range"`
}

type catalogEntry struct {
	ID                       string                   `json:"@id"`
	Type                     string                   `json:"@type"`
	Authors                  string                   `json:"authors"`
	DependencyGroups         []catalogDependencyGroup `json:"dependencyGroups,omitempty"`
	Description              string                   `json:"description"`
	IconURL                  string                   `json:"iconUrl,omitempty"`
	PackageID                string                   `json:"id"`
	Language                 string                   `json:"language,omitempty"`
	LicenseURL               string                   `json:"licenseUrl,omitempty"`
	LicenseExpression        string                   `json:"licenseExpression,omitempty"`
	Listed                   bool                     `json:"listed"`
	Deprecation              *registrationDeprecation `json:"deprecation,omitempty"`
	MinClientVersion         string                   `json:"minClientVersion,omitempty"`
	PackageContent           string                   `json:"packageContent"`
	ProjectURL               string                   `json:"projectUrl,omitempty"`
	Published                string                   `json:"published"`
	RequireLicenseAcceptance bool                     `json:"requireLicenseAcceptance"`
	Summary                  string                   `json:"summary,omitempty"`
	Tags                     []string                 `json:"tags"`
	Title                    string                   `json:"title,omitempty"`
	Version                  string                   `json:"version"`
}

type registrationLeaf struct {
	ID              string       `json:"@id"`
	Type            string       `json:"@type"`
	CommitID        string       `json:"commitId"`
	CommitTimeStamp string       `json:"commitTimeStamp"`
	CatalogEntry    catalogEntry `json:"catalogEntry"`
	PackageContent  string       `json:"packageContent"`
	Registration    string       `json:"registration"`
}

type registrationPage struct {
	ID              string             `json:"@id"`
	Type            string             `json:"@type"`
	CommitID        string             `json:"commitId"`
	CommitTimeStamp string             `json:"commitTimeStamp"`
	Count           int                `json:"count"`
	Items           []registrationLeaf `json:"items,omitempty"`
	Lower           string             `json:"lower"`
	Parent          string             `json:"parent"`
	Upper           string             `json:"upper"`
}

type registrationIndex struct {
	ID              string             `json:"@id"`
	Type            []string           `json:"@type"`
	CommitID        string             `json:"commitId"`
	CommitTimeStamp string             `json:"commitTimeStamp"`
	Count           int                `json:"count"`
	Items           []registrationPage `json:"items"`
}

// standaloneLeaf is a registration leaf document, which names its catalog
// entry by URL.
type standaloneLeaf struct {
	ID             string `json:"@id"`
	Type           string `json:"@type"`
	CatalogEntry   string `json:"catalogEntry"`
	Listed         bool   `json:"listed"`
	PackageContent string `json:"packageContent"`
	Published      string `json:"published"`
	Registration   string `json:"registration"`
}

func timestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}

func publishedOf(v nugetpackage.Version) string {
	if !v.Listed {
		return unlistedPublished
	}
	return timestamp(v.PublishedAt)
}

// entryFor builds the catalog entry of a version. A hosted registry has no
// catalog, so the entry is identified by its leaf URL.
func entryFor(urls registrationURLs, pkg nugetpackage.Package, v nugetpackage.Version) catalogEntry {
	leaf := urls.leaf(pkg.Key, v.VersionKey)
	md := v.Metadata
	e := catalogEntry{
		ID:                       leaf,
		Type:                     "PackageDetails",
		Authors:                  md.Authors,
		Description:              md.Description,
		IconURL:                  md.IconURL,
		PackageID:                pkg.DisplayID,
		Language:                 md.Language,
		LicenseURL:               md.LicenseURL,
		Listed:                   v.Listed,
		MinClientVersion:         md.MinClientVersion,
		PackageContent:           urls.content(pkg.Key, v.VersionKey),
		ProjectURL:               md.ProjectURL,
		Published:                publishedOf(v),
		RequireLicenseAcceptance: md.RequireLicenseAcceptance,
		Summary:                  md.Summary,
		Tags:                     strings.Fields(md.Tags),
		Title:                    md.Title,
		Version:                  v.VersionKey,
	}
	if md.LicenseType == "expression" {
		e.LicenseExpression = md.License
	}
	if d := v.Deprecation; d != nil {
		e.Deprecation = &registrationDeprecation{ID: leaf + "#deprecation", Type: "deprecation", Reasons: d.Reasons, Message: d.Message}
		if d.AlternateID != "" {
			rng := d.AlternateRange
			if rng == "" {
				rng = "*"
			}
			e.Deprecation.Alternate = &registrationAlternate{ID: leaf + "#deprecation/alternatePackage", Type: "AlternatePackage", PackageID: d.AlternateID, Range: rng}
		}
	}
	for _, g := range md.DependencyGroups {
		groupID := leaf + "#dependencyGroup"
		if g.TargetFramework != "" {
			groupID += "/" + g.TargetFramework
		}
		group := catalogDependencyGroup{ID: groupID, Type: "PackageDependencyGroup", TargetFramework: g.TargetFramework}
		for _, d := range g.Dependencies {
			group.Dependencies = append(group.Dependencies, catalogDependency{
				ID: groupID + "/" + d.ID, Type: "PackageDependency", DependencyID: d.ID, Range: d.Range,
				Registration: urls.index(nugetpackage.IDKey(d.ID)),
			})
		}
		e.DependencyGroups = append(e.DependencyGroups, group)
	}
	return e
}

func leafFor(urls registrationURLs, pkg nugetpackage.Package, v nugetpackage.Version) registrationLeaf {
	return registrationLeaf{
		ID: urls.leaf(pkg.Key, v.VersionKey), Type: "Package",
		CommitID: v.ID, CommitTimeStamp: timestamp(v.PublishedAt),
		CatalogEntry:   entryFor(urls, pkg, v),
		PackageContent: urls.content(pkg.Key, v.VersionKey),
		Registration:   urls.index(pkg.Key),
	}
}

// hiveVersions returns the versions a registration hive serves, oldest first:
// the plain hive leaves out SemVer 2.0.0 packages, which older clients cannot
// read.
func hiveVersions(versions []nugetpackage.Version, semver2 bool) []nugetpackage.Version {
	out := make([]nugetpackage.Version, 0, len(versions))
	for _, v := range sortedVersions(versions) {
		if semver2 || !v.IsSemVer2 {
			out = append(out, v)
		}
	}
	return out
}

// chunks splits versions into the registration pages: one page below
// inlineLimit versions, else pages of pageSize.
func chunks(versions []nugetpackage.Version) [][]nugetpackage.Version {
	size := pageSize
	if len(versions) < inlineLimit {
		size = len(versions)
	}
	var out [][]nugetpackage.Version
	for len(versions) > 0 {
		n := min(size, len(versions))
		out = append(out, versions[:n])
		versions = versions[n:]
	}
	return out
}

func newestCommit(versions []nugetpackage.Version) (id, at string) {
	var latest nugetpackage.Version
	for _, v := range versions {
		if v.PublishedAt.After(latest.PublishedAt) {
			latest = v
		}
	}
	return latest.ID, timestamp(latest.PublishedAt)
}

// registrationVariant names one registration document for the ETag: the
// documents of a package differ by hive, by the URLs they carry and by which
// page or leaf they are.
func registrationVariant(publicURL string, semver2 bool, doc string) string {
	hive := "plain"
	if semver2 {
		hive = "semver2"
	}
	return "registration/" + hive + "/" + doc + "/" + publicURL
}

// registrationVersions loads the versions of id a hive serves, or answers the
// error or a 304 and reports false. The documents carry a strong ETag and
// Last-Modified from the package row, so a conditional request is a 304 after
// one indexed read.
func (e *Handler) registrationVersions(c *gin.Context, reg registries.Registry, id string, semver2 bool, publicURL, doc string) (pkg nugetpackage.Package, versions []nugetpackage.Version, etag string, ok bool) {
	pkg, etag, blocked, done := e.notModified(c, reg, id, registrationVariant(publicURL, semver2, doc))
	if done {
		return pkg, nil, "", false
	}
	_, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, id)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		dropValidators(c)
		c.String(http.StatusNotFound, "package not found")
		return pkg, nil, "", false
	case err != nil:
		dropValidators(c)
		lookupFailed(c, "registration "+id, err)
		return pkg, nil, "", false
	}
	versions = hiveVersions(versions, semver2)
	if len(versions) == 0 {
		dropValidators(c)
		c.String(http.StatusNotFound, "package not found")
		return pkg, nil, "", false
	}
	for i := range versions {
		markBlocked(&versions[i], blocked)
	}
	return pkg, versions, etag, true
}

// markBlocked shows a version the governance blocklist blocks as unlisted
// and, unless its author deprecated it, deprecated with the reason its
// download gets, which `dotnet list package --deprecated` and IDEs show.
func markBlocked(v *nugetpackage.Version, blocked func(string) string) {
	if blocked == nil {
		return
	}
	msg := blocked(v.VersionKey)
	if msg == "" {
		return
	}
	v.Listed = false
	if v.Deprecation == nil {
		v.Deprecation = &nugetpackage.Deprecation{Reasons: []string{"Other"}, Message: msg}
	}
}

// ServeRegistrationIndex serves id's registration index from the hosted
// registry reg: one inline page below 128 versions, else pages of 64 that
// the client fetches from ServeRegistrationPage. semver2 selects the hive
// that includes SemVer 2.0.0 packages.
func (e *Handler) ServeRegistrationIndex(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id string) {
	pkg, versions, etag, ok := e.registrationVersions(c, reg, id, semver2, publicURL, "index")
	if !ok {
		return
	}
	urls := newRegistrationURLs(publicURL, semver2)
	commit, at := newestCommit(versions)
	index := registrationIndex{
		ID:       urls.index(pkg.Key),
		Type:     []string{"catalog:CatalogRoot", "PackageRegistration", "catalog:Permalink"},
		CommitID: commit, CommitTimeStamp: at,
	}
	inline := len(versions) < inlineLimit
	for _, chunk := range chunks(versions) {
		lower, upper := chunk[0].VersionKey, chunk[len(chunk)-1].VersionKey
		pageCommit, pageAt := newestCommit(chunk)
		page := registrationPage{
			ID: urls.page(pkg.Key, lower, upper), Type: "catalog:CatalogPage",
			CommitID: pageCommit, CommitTimeStamp: pageAt,
			Count: len(chunk), Lower: lower, Upper: upper, Parent: urls.index(pkg.Key),
		}
		if inline {
			for _, v := range chunk {
				page.Items = append(page.Items, leafFor(urls, pkg, v))
			}
		}
		index.Items = append(index.Items, page)
	}
	index.Count = len(index.Items)
	serveJSON(c, index, etag, e.lastModified(pkg))
}

// ServeRegistrationPage serves one page of id's registration: the versions
// from lower to upper inclusive.
func (e *Handler) ServeRegistrationPage(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id, lower, upper string) {
	pkg, versions, etag, ok := e.registrationVersions(c, reg, id, semver2, publicURL, "page/"+lower+"/"+upper)
	if !ok {
		return
	}
	urls := newRegistrationURLs(publicURL, semver2)
	var items []nugetpackage.Version
	for _, v := range versions {
		if nugetpackage.CompareKeys(v.VersionKey, lower) >= 0 && nugetpackage.CompareKeys(v.VersionKey, upper) <= 0 {
			items = append(items, v)
		}
	}
	if len(items) == 0 {
		dropValidators(c)
		c.String(http.StatusNotFound, "page not found")
		return
	}
	commit, at := newestCommit(items)
	page := registrationPage{
		ID: urls.page(pkg.Key, lower, upper), Type: "catalog:CatalogPage",
		CommitID: commit, CommitTimeStamp: at,
		Count: len(items), Lower: lower, Upper: upper, Parent: urls.index(pkg.Key),
	}
	for _, v := range items {
		page.Items = append(page.Items, leafFor(urls, pkg, v))
	}
	serveJSON(c, page, etag, e.lastModified(pkg))
}

// ServeRegistrationLeaf serves the registration leaf of one version. The
// version may be spelled any way NuGet reads as that version.
func (e *Handler) ServeRegistrationLeaf(c *gin.Context, reg registries.Registry, publicURL string, semver2 bool, id, version string) {
	key, err := nugetpackage.ParseVersion(version)
	if err != nil {
		c.String(http.StatusNotFound, "package not found")
		return
	}
	pkg, etag, blocked, done := e.notModified(c, reg, id, registrationVariant(publicURL, semver2, "leaf/"+key))
	if done {
		return
	}
	_, v, err := e.Store.GetVersion(c.Request.Context(), reg.TenantID, reg.ID, id, version)
	switch {
	case errors.Is(err, nugetpackage.ErrNotFound):
		dropValidators(c)
		c.String(http.StatusNotFound, "package not found")
		return
	case err != nil:
		dropValidators(c)
		lookupFailed(c, "registration leaf "+id+" "+version, err)
		return
	}
	if v.IsSemVer2 && !semver2 {
		dropValidators(c)
		c.String(http.StatusNotFound, "package not found")
		return
	}
	markBlocked(&v, blocked)
	urls := newRegistrationURLs(publicURL, semver2)
	leaf := urls.leaf(pkg.Key, v.VersionKey)
	serveJSON(c, standaloneLeaf{
		ID: leaf, Type: "Package", CatalogEntry: leaf, Listed: v.Listed,
		PackageContent: urls.content(pkg.Key, v.VersionKey), Published: publishedOf(v),
		Registration: urls.index(pkg.Key),
	}, etag, e.lastModified(pkg))
}
