package nuget

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ErrNoPackageBase is returned for a service index that does not advertise a
// flat container (PackageBaseAddress/3.0.0), without which no package can be
// downloaded.
var ErrNoPackageBase = errors.New("nuget: service index has no PackageBaseAddress/3.0.0 resource")

// Hive is one registration hive an upstream advertises.
type Hive struct {
	// Base is the hive's base URL, with a trailing slash.
	Base string
	// SemVer2 is true for the hive that also holds SemVer 2.0.0 packages
	// (RegistrationsBaseUrl/3.6.0).
	SemVer2 bool
}

// Resources are the resources of an upstream's v3 service index that a mirror
// uses, picked from the entries the index lists. Empty means the upstream does
// not offer it.
// https://learn.microsoft.com/en-us/nuget/api/service-index
type Resources struct {
	// PackageBase is the flat container's base URL, with a trailing slash.
	PackageBase string
	// Registration and RegistrationSemVer2 are the base URLs of the hive
	// without and with SemVer 2.0.0 packages, with a trailing slash.
	Registration        string
	RegistrationSemVer2 string
	// Hives lists every registration hive the index names, so a URL in a
	// search result can be mapped back to the hive it belongs to.
	Hives []Hive
	// Search and Autocomplete are the search and autocomplete query URLs.
	Search       string
	Autocomplete string
	// RepositorySignatures is the URL of the document naming the certificates
	// the feed signs its packages with; empty when the feed signs nothing.
	RepositorySignatures string
}

// Preferred types, most wanted first. The plain registration hive is chosen
// over the gzipped one, which a client cannot tell apart from the plain one.
var (
	packageBaseTypes     = []string{"PackageBaseAddress/3.0.0"}
	registrationTypes    = []string{"RegistrationsBaseUrl/3.0.0-rc", "RegistrationsBaseUrl/3.0.0-beta", "RegistrationsBaseUrl", "RegistrationsBaseUrl/3.4.0"}
	registrationSemVer2  = []string{"RegistrationsBaseUrl/3.6.0"}
	searchTypes          = []string{"SearchQueryService/3.5.0", "SearchQueryService/3.0.0-rc", "SearchQueryService/3.0.0-beta", "SearchQueryService"}
	autocompleteTypes    = []string{"SearchAutocompleteService/3.5.0", "SearchAutocompleteService/3.0.0-rc", "SearchAutocompleteService/3.0.0-beta", "SearchAutocompleteService"}
	repositorySigTypes   = []string{"RepositorySignatures/5.0.0", "RepositorySignatures/4.9.0", "RepositorySignatures/4.7.0"}
	allRegistrationTypes = append(append([]string(nil), registrationTypes...), registrationSemVer2...)
)

// ParseServiceIndex reads the resources a mirror needs from an upstream's
// service index. An entry whose @id is not an absolute http(s) URL without
// credentials is ignored. A document without a resources array, or without a
// flat container, is an error.
func ParseServiceIndex(body []byte) (Resources, error) {
	var doc struct {
		Resources []struct {
			ID   string `json:"@id"`
			Type string `json:"@type"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Resources{}, fmt.Errorf("nuget: invalid service index: %w", err)
	}
	if doc.Resources == nil {
		return Resources{}, errors.New("nuget: invalid service index: no resources array")
	}
	first := func(types []string) string {
		for _, want := range types {
			for _, r := range doc.Resources {
				if strings.EqualFold(r.Type, want) && validResourceURL(r.ID) {
					return r.ID
				}
			}
		}
		return ""
	}
	res := Resources{
		PackageBase:         withSlash(first(packageBaseTypes)),
		Registration:        withSlash(first(registrationTypes)),
		RegistrationSemVer2: withSlash(first(registrationSemVer2)),
		Search:              first(searchTypes),
		Autocomplete:        first(autocompleteTypes),

		RepositorySignatures: first(repositorySigTypes),
	}
	if res.PackageBase == "" {
		return Resources{}, ErrNoPackageBase
	}
	seen := map[string]bool{}
	for _, r := range doc.Resources {
		for _, t := range allRegistrationTypes {
			if !strings.EqualFold(r.Type, t) || !validResourceURL(r.ID) || seen[r.ID] {
				continue
			}
			seen[r.ID] = true
			res.Hives = append(res.Hives, Hive{Base: withSlash(r.ID), SemVer2: strings.EqualFold(t, "RegistrationsBaseUrl/3.6.0")})
		}
	}
	return res, nil
}

func withSlash(s string) string {
	if s == "" || strings.HasSuffix(s, "/") {
		return s
	}
	return s + "/"
}

func validResourceURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}
