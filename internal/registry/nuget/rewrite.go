package nuget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Registry paths of a mirror under its public URL. Each is a hive served from
// the upstream's own hive of that kind.
const (
	RegistrationPath        = "/v3/registration/"
	RegistrationSemVer2Path = "/v3/registration-semver2/"
	flatContainerPath       = "/v3-flatcontainer/"
	searchPath              = "/v3/search"
	autocompletePath        = "/v3/autocomplete"
)

var (
	idRe      = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	versionRe = regexp.MustCompile(`^[A-Za-z0-9._+~-]{1,256}$`)
)

// ValidID reports whether id is a package id a mirror forwards: ASCII letters,
// digits, dots, dashes and underscores, never "." or "..".
func ValidID(id string) bool { return idRe.MatchString(id) && id != "." && id != ".." }

// ValidVersion reports whether v is a version string a mirror forwards.
func ValidVersion(v string) bool { return versionRe.MatchString(v) && v != "." && v != ".." }

// ServiceIndex builds the service index a mirror serves at registryURL (the
// registry's public URL, no trailing slash) from what its upstream offers.
// Only resources kurra serves are listed: the flat container, the
// registration hives and search the upstream has. Publish, symbol publish,
// repository signature, catalog, vulnerability and every other resource are
// left out: a mirror takes no pushes, RepositorySignatures would make .NET
// require every package to be repository-signed (NU3004), and the rest would
// point the client at the upstream directly.
func ServiceIndex(res Resources, registryURL string) ([]byte, error) {
	type entry struct {
		ID   string `json:"@id"`
		Type string `json:"@type"`
	}
	var out []entry
	add := func(id string, types ...string) {
		for _, t := range types {
			out = append(out, entry{ID: id, Type: t})
		}
	}
	add(registryURL+flatContainerPath, "PackageBaseAddress/3.0.0")
	if res.Registration != "" {
		add(registryURL+RegistrationPath, "RegistrationsBaseUrl", "RegistrationsBaseUrl/3.0.0-beta", "RegistrationsBaseUrl/3.0.0-rc")
	}
	if res.RegistrationSemVer2 != "" {
		add(registryURL+RegistrationSemVer2Path, "RegistrationsBaseUrl/3.6.0")
	}
	if res.Search != "" {
		add(registryURL+searchPath, "SearchQueryService", "SearchQueryService/3.0.0-beta", "SearchQueryService/3.0.0-rc", "SearchQueryService/3.5.0")
	}
	if res.Autocomplete != "" {
		add(registryURL+autocompletePath, "SearchAutocompleteService", "SearchAutocompleteService/3.0.0-beta", "SearchAutocompleteService/3.0.0-rc", "SearchAutocompleteService/3.5.0")
	}
	return encodeJSON(map[string]any{"version": "3.0.0", "resources": out})
}

func decodeJSON(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON document")
	}
	return nil
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func trimPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return "", false
}

// registrationRewriter points a registration document of the upstream hive
// upBase at the registry. The catalog is not proxied, so a catalogEntry keeps
// the upstream's catalog URLs; every other URL is rewritten or removed.
type registrationRewriter struct {
	upBase, upFlat   string
	ourBase, ourFlat string
}

// RewriteRegistration rewrites a registration index, page or leaf fetched from
// the upstream hive whose base is hiveBase (flat container base flatBase) so
// that every URL points at the registry at registryURL. semver2 selects which
// of the registry's two hives the document is served from. Page, index and
// leaf URLs (@id, parent) that are not under hiveBase make the document
// unusable and are an error; a registration or packageContent URL that cannot
// be mapped is removed rather than left pointing at the upstream.
func RewriteRegistration(body []byte, hiveBase, flatBase, registryURL string, semver2 bool) ([]byte, error) {
	r := &registrationRewriter{upBase: hiveBase, upFlat: flatBase, ourBase: registryURL + RegistrationPath, ourFlat: registryURL + flatContainerPath}
	if semver2 {
		r.ourBase = registryURL + RegistrationSemVer2Path
	}
	var doc any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid registration document: %w", err)
	}
	if _, ok := doc.(map[string]any); !ok {
		return nil, errors.New("nuget: registration document is not an object")
	}
	if err := r.walk(doc, false); err != nil {
		return nil, err
	}
	return encodeJSON(doc)
}

func (r *registrationRewriter) walk(v any, inCatalog bool) error {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if err := r.walk(e, inCatalog); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, child := range x {
			s, isString := child.(string)
			switch {
			case !inCatalog && (k == "@id" || k == "parent") && isString:
				rest, ok := trimPrefixFold(s, r.upBase)
				if !ok {
					return fmt.Errorf("nuget: registration URL %q is outside the hive", s)
				}
				x[k] = r.ourBase + rest
			case k == "registration" && isString:
				if rest, ok := trimPrefixFold(s, r.upBase); ok {
					x[k] = r.ourBase + rest
				} else {
					delete(x, k)
				}
			case k == "packageContent" && isString:
				if rest, ok := trimPrefixFold(s, r.upFlat); ok {
					x[k] = r.ourFlat + rest
				} else if u, ok := r.derivePackageContent(x); ok {
					x[k] = u
				} else {
					delete(x, k)
				}
			case k == "catalogEntry":
				if err := r.walk(child, true); err != nil {
					return err
				}
			default:
				if err := r.walk(child, inCatalog); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// derivePackageContent builds the flat container URL of the package a leaf
// describes from its catalogEntry's id and version.
func (r *registrationRewriter) derivePackageContent(leaf map[string]any) (string, bool) {
	entry, _ := leaf["catalogEntry"].(map[string]any)
	id, _ := entry["id"].(string)
	version, _ := entry["version"].(string)
	version, _, _ = strings.Cut(version, "+")
	id, version = strings.ToLower(id), strings.ToLower(version)
	if !ValidID(id) || !ValidVersion(version) {
		return "", false
	}
	return r.ourFlat + id + "/" + version + "/" + id + "." + version + ".nupkg", true
}

// RewriteSearch rewrites a search result so that its registration URLs point
// at the registry at registryURL, mapped from the upstream hive they name or,
// for a URL no hive of the upstream names, derived from the package id and
// version. Rows for which deny reports true are dropped and totalHits is
// reduced by as many.
func RewriteSearch(body []byte, res Resources, registryURL string, deny func(id string) bool) ([]byte, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid search result: %w", err)
	}
	rows, ok := doc["data"].([]any)
	if !ok {
		return nil, errors.New("nuget: search result has no data array")
	}
	mapURL := func(s string) (string, bool) {
		for _, h := range res.Hives {
			if rest, ok := trimPrefixFold(s, h.Base); ok {
				if h.SemVer2 {
					return registryURL + RegistrationSemVer2Path + rest, true
				}
				return registryURL + RegistrationPath + rest, true
			}
		}
		return "", false
	}
	kept := make([]any, 0, len(rows))
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			return nil, errors.New("nuget: search result row is not an object")
		}
		id, _ := m["id"].(string)
		if deny != nil && deny(id) {
			continue
		}
		lower := strings.ToLower(id)
		for _, k := range []string{"@id", "registration"} {
			s, isString := m[k].(string)
			if !isString {
				continue
			}
			if u, ok := mapURL(s); ok {
				m[k] = u
			} else if ValidID(lower) {
				m[k] = registryURL + RegistrationPath + lower + "/index.json"
			} else {
				delete(m, k)
			}
		}
		versions, _ := m["versions"].([]any)
		for _, v := range versions {
			vm, ok := v.(map[string]any)
			if !ok {
				continue
			}
			s, isString := vm["@id"].(string)
			if !isString {
				continue
			}
			version, _ := vm["version"].(string)
			version, _, _ = strings.Cut(strings.ToLower(version), "+")
			if u, ok := mapURL(s); ok {
				vm["@id"] = u
			} else if ValidID(lower) && ValidVersion(version) {
				vm["@id"] = registryURL + RegistrationPath + lower + "/" + version + ".json"
			} else {
				delete(vm, "@id")
			}
		}
		kept = append(kept, m)
	}
	adjustTotalHits(doc, len(rows)-len(kept))
	doc["data"] = kept
	return encodeJSON(doc)
}

// RewriteAutocomplete drops the ids deny reports from an autocomplete result
// that lists package ids, reducing totalHits by as many. A result of versions
// holds nothing to filter.
func RewriteAutocomplete(body []byte, deny func(id string) bool) ([]byte, error) {
	var doc map[string]any
	if err := decodeJSON(body, &doc); err != nil {
		return nil, fmt.Errorf("nuget: invalid autocomplete result: %w", err)
	}
	rows, ok := doc["data"].([]any)
	if !ok {
		return nil, errors.New("nuget: autocomplete result has no data array")
	}
	kept := make([]any, 0, len(rows))
	for _, row := range rows {
		if s, ok := row.(string); ok && deny != nil && deny(s) {
			continue
		}
		kept = append(kept, row)
	}
	adjustTotalHits(doc, len(rows)-len(kept))
	doc["data"] = kept
	return encodeJSON(doc)
}

func adjustTotalHits(doc map[string]any, dropped int) {
	if dropped == 0 {
		return
	}
	n, ok := doc["totalHits"].(json.Number)
	if !ok {
		return
	}
	hits, err := n.Int64()
	if err != nil {
		return
	}
	doc["totalHits"] = max(hits-int64(dropped), 0)
}
