package terraform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Metadata artifacts are told apart by their Path.
const (
	// DiscoveryPath is the artifact that stands for the registry's service
	// discovery document, which belongs to the registry and not to a package.
	DiscoveryPath = "discovery"
	// VersionsPath is a provider's or module's version list.
	VersionsPath = "versions"
	// ProviderDownloadPrefix is followed by "{os}/{arch}": a provider
	// version's download metadata.
	ProviderDownloadPrefix = "download/"
	// ModuleDownloadPath is a module version's download endpoint.
	ModuleDownloadPath = "download"
)

// moduleSourceBodyLimit caps the body read from a module download answer for
// a JSON "location".
const moduleSourceBodyLimit = 64 << 10

// ModuleName is the Artifact.Name of a module: "modules/{namespace}/{name}/{system}".
func ModuleName(namespace, name, system string) string {
	return "modules/" + namespace + "/" + name + "/" + system
}

// ProviderName is the Artifact.Name of a provider: "providers/{namespace}/{type}".
func ProviderName(namespace, typ string) string {
	return "providers/" + namespace + "/" + typ
}

// ParseModuleName reverses ModuleName.
func ParseModuleName(name string) (namespace, mod, system string, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "modules" {
		return "", "", "", false
	}
	return parts[1], parts[2], parts[3], true
}

// ValidSegment reports whether s can be one segment of a registry URL: letters,
// digits and . _ + - only, and not a dot segment. Addresses, versions and
// platforms go into upstream URLs and storage keys, so anything else is
// refused outright.
func ValidSegment(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '+', r == '-':
		default:
			return false
		}
	}
	return true
}

// MetadataURL is the upstream URL art's metadata is fetched from: the
// discovery document, or a version list or download-metadata document in the
// service the discovery document names. It is also what a relative location in
// the answer is resolved against.
func (a *Adapter) MetadataURL(art registry.Artifact) (string, error) {
	if art.Path == DiscoveryPath {
		return a.Upstream + "/.well-known/terraform.json", nil
	}
	if ns, typ, ok := ParseProviderName(art.Name); ok {
		if a.ProvidersURL == "" {
			return "", ErrNoService
		}
		base := a.ProvidersURL + "/" + ns + "/" + typ
		switch {
		case !ValidSegment(ns) || !ValidSegment(typ):
		case art.Path == VersionsPath:
			return base + "/versions", nil
		case strings.HasPrefix(art.Path, ProviderDownloadPrefix):
			osArch := strings.Split(strings.TrimPrefix(art.Path, ProviderDownloadPrefix), "/")
			if len(osArch) == 2 && ValidSegment(art.Version) && ValidSegment(osArch[0]) && ValidSegment(osArch[1]) {
				return base + "/" + art.Version + "/" + art.Path, nil
			}
		}
	}
	if ns, mod, system, ok := ParseModuleName(art.Name); ok {
		if a.ModulesURL == "" {
			return "", ErrNoService
		}
		base := a.ModulesURL + "/" + ns + "/" + mod + "/" + system
		switch {
		case !ValidSegment(ns) || !ValidSegment(mod) || !ValidSegment(system):
		case art.Path == VersionsPath:
			return base + "/versions", nil
		case art.Path == ModuleDownloadPath && ValidSegment(art.Version):
			return base + "/" + art.Version + "/download", nil
		}
	}
	return "", fmt.Errorf("terraform: no metadata document for %q %q", art.Name, art.Path)
}

// ErrNoService is returned when a request needs a service the registry does
// not offer.
var ErrNoService = errors.New("terraform: the registry does not offer this service")

// FetchMetadata implements registry.MetadataAdapter. Discovery, version lists
// and provider download metadata come back as the registry sent them. A module
// download answer is normalised: the registry's 204 with X-Terraform-Get, or a
// 200 with a JSON "location", comes back as 200 and {"location": "<absolute
// URL>"}, with a relative location resolved against the request URL; its body
// is never relayed, since a 200 may carry fields (OpenTofu's
// use_registry_credentials among them) that make a client send its credentials
// elsewhere. The registry's credential is attached only to requests for its
// own origin.
func (a *Adapter) FetchMetadata(ctx context.Context, art registry.Artifact, cred *registry.Credential, _ string) (registry.MetadataResult, error) {
	target, err := a.MetadataURL(art)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	resp, err := a.do(ctx, target, cred)
	if err != nil {
		return registry.MetadataResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if art.Path == ModuleDownloadPath {
		return a.moduleDownloadResult(resp, target)
	}
	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, a.metadataLimit())
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: resp.StatusCode, Body: body, ContentType: resp.Header.Get("Content-Type"), CacheControl: registry.CacheControlHeader(resp.Header), Age: resp.Header.Get("Age")}, nil
}

func (a *Adapter) moduleDownloadResult(resp *http.Response, target string) (registry.MetadataResult, error) {
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
	default:
		return registry.MetadataResult{StatusCode: resp.StatusCode}, nil
	}
	source := resp.Header.Get("X-Terraform-Get")
	if source == "" && resp.StatusCode == http.StatusOK {
		var doc struct {
			Location string `json:"location"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, moduleSourceBodyLimit)).Decode(&doc); err != nil {
			return registry.MetadataResult{}, fmt.Errorf("terraform: module download answer: %w", err)
		}
		source = doc.Location
	}
	if source == "" {
		return registry.MetadataResult{}, errors.New("terraform: module download answer names no location")
	}
	// The request URL after redirects is what a relative location is relative to.
	base := target
	if resp.Request != nil && resp.Request.URL != nil {
		base = resp.Request.URL.String()
	}
	source = ResolveModuleSource(base, source)
	body, err := json.Marshal(map[string]string{"location": source})
	if err != nil {
		return registry.MetadataResult{}, err
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: body, ContentType: "application/json"}, nil
}

// ResolveModuleSource makes a module location absolute against base, the URL
// of the answer that carried it. A location is relative when it starts with
// "/", "./" or "../" (go-getter resolves those the same way); anything else,
// including forced getters such as "git::https://...", is returned unchanged.
func ResolveModuleSource(base, source string) string {
	if !strings.HasPrefix(source, "/") && !strings.HasPrefix(source, "./") && !strings.HasPrefix(source, "../") {
		return source
	}
	b, err := url.Parse(base)
	if err != nil {
		return source
	}
	ref, err := url.Parse(source)
	if err != nil {
		return source
	}
	return b.ResolveReference(ref).String()
}

// Services are the provider and module service locations of a registry.
type Services struct {
	Providers string
	Modules   string
}

// DefaultServices are the locations of a registry that publishes no discovery
// document: the conventional /v1/providers and /v1/modules under its base URL.
func (a *Adapter) DefaultServices() Services {
	return Services{Providers: a.Upstream + "/v1/providers", Modules: a.Upstream + "/v1/modules"}
}

// ParseDiscovery reads the providers.v1 and modules.v1 services of a discovery
// document that was fetched from discoveryURL. A location may be relative to
// that URL; one that is not an http(s) URL is an error. A service the document
// does not name is left empty.
func ParseDiscovery(body []byte, discoveryURL string) (Services, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return Services{}, fmt.Errorf("terraform: discovery document: %w", err)
	}
	base, err := url.Parse(discoveryURL)
	if err != nil {
		return Services{}, err
	}
	resolve := func(key string) (string, error) {
		raw, ok := doc[key]
		if !ok {
			return "", nil
		}
		var loc string
		if err := json.Unmarshal(raw, &loc); err != nil || loc == "" {
			return "", nil
		}
		u, err := base.Parse(loc)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return "", fmt.Errorf("terraform: discovery %s is not an http(s) URL", key)
		}
		return strings.TrimRight(u.String(), "/"), nil
	}
	var s Services
	if s.Providers, err = resolve("providers.v1"); err != nil {
		return Services{}, err
	}
	if s.Modules, err = resolve("modules.v1"); err != nil {
		return Services{}, err
	}
	return s, nil
}

var _ registry.MetadataAdapter = (*Adapter)(nil)
