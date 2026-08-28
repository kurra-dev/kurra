package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
	tfregistry "github.com/therealgambo/cachegate/internal/registry/terraform"
)

// terraformProvidersUpstream and terraformModulesUpstream point at the
// public Terraform Registry. Vars, not consts, so tests can point them at a
// fake server (see maven.go's mavenUpstream for the same pattern).
var (
	terraformProvidersUpstream = "https://registry.terraform.io/v1/providers"
	terraformModulesUpstream   = "https://registry.terraform.io/v1/modules"
)

// Expected routes (added to internal/api/router.go by whoever integrates
// this adapter — not this file, see the task's hard constraints):
//
//	GET /.well-known/terraform.json                                                     -> terraformDiscoveryHandler                       (no auth: discovery precedes credential selection)
//	GET /oauth/terraform/authz                                                          -> terraformAuthzHandler                            (no auth: this *is* the login step — see terraform_oauth.go)
//	POST /oauth/terraform/authz                                                         -> terraformAuthzApproveHandler(deps)               (see terraform_oauth.go)
//	POST /oauth/terraform/token                                                         -> terraformTokenHandler(deps)                      (see terraform_oauth.go)
//	GET /terraform/providers/v1/{namespace}/{type}/versions                             -> withTerraformAuth(terraformProviderVersionsHandler)
//	GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}       -> withTerraformAuth(terraformProviderDownloadMetaHandler)
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc}  -> terraformProviderArchiveHandler(deps)  (self-authenticates off {enc} — see its doc)
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/versions                      -> withTerraformAuth(terraformModuleVersionsHandler)
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download            -> withTerraformAuth(terraformModuleDownloadMetaHandler)
//	GET /terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}       -> terraformModuleArchiveHandler(deps)    (self-authenticates off {enc} — see its doc)
//
// {enc} is an EncodeUpstreamURL-encoded upstream archive URL plus the
// requesting tenant/project and an expiry — see registry/terraform's
// package doc for why a plain name/version path can't carry this the way
// npm/PyPI/NuGet do, and why the archive routes authenticate off {enc}
// itself rather than withTerraformAuth like every route above them.
//
// The `terraform login`/`tofu login` OAuth2 dance (login.v1 below) is
// implemented in terraform_oauth.go, not this file — see its package-level
// doc for the design.

// withTerraformAuth requires a bearer token — what `terraform login` and
// static `credentials` blocks in .terraformrc send. Confirmed live against
// a real `terraform init` for the routes it guards; the two archive routes
// deliberately don't use it — see terraformProviderArchiveHandler's doc.
func withTerraformAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return withToken(tokens, bearerToken, h)
}

// terraformDiscoveryHandler serves /.well-known/terraform.json, pointing
// the providers.v1/modules.v1 service identifiers — and, for `terraform
// login`/`tofu login`, login.v1 — at cachegate's own routes. Deliberately
// not behind withTerraformAuth: real registries serve discovery
// unauthenticated, since it's how the CLI learns where to send credentials
// in the first place. login.v1's URLs are built from the request itself
// (selfBaseURL), not hardcoded, so this works behind whatever host/port
// it's actually reached on — see terraform_oauth.go for the login flow
// these point at. No logout.v1: see terraform_oauth.go's doc for why.
func terraformDiscoveryHandler(w http.ResponseWriter, r *http.Request) {
	base := selfBaseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"providers.v1": "/terraform/providers/v1/",
		"modules.v1":   "/terraform/modules/v1/",
		"login.v1": map[string]any{
			"client":      terraformOAuthClientID,
			"grant_types": []string{"authz_code"},
			"authz":       base + "/oauth/terraform/authz",
			"token":       base + "/oauth/terraform/token",
			"ports":       []int{terraformOAuthPortLow, terraformOAuthPortHigh},
		},
	})
}

// terraformProviderVersionsHandler live-proxies the provider version list —
// mutable as new versions publish, same reasoning as npm's package doc.
// The response body carries no download URLs, so nothing needs rewriting.
func terraformProviderVersionsHandler(w http.ResponseWriter, r *http.Request) {
	upstreamURL := fmt.Sprintf("%s/%s/%s/versions", terraformProvidersUpstream, r.PathValue("namespace"), r.PathValue("type"))
	terraformProxyJSON(w, r, upstreamURL, nil)
}

// terraformProviderDownloadMetaHandler live-proxies a provider's
// download-metadata document, rewriting download_url to cachegate's own
// archive route. shasums_url/shasums_signature_url are left pointing at
// upstream unrewritten — signature/checksum verification isn't cached, a
// deliberate scope cut (see tests/terraform/README.md); `terraform init`
// still works, those files just aren't served from cachegate.
func terraformProviderDownloadMetaHandler(w http.ResponseWriter, r *http.Request) {
	namespace, typ := r.PathValue("namespace"), r.PathValue("type")
	version, os_, arch := r.PathValue("version"), r.PathValue("os"), r.PathValue("arch")
	principal := principalFrom(r)

	upstreamURL := fmt.Sprintf("%s/%s/%s/%s/download/%s/%s", terraformProvidersUpstream, namespace, typ, version, os_, arch)

	terraformProxyJSON(w, r, upstreamURL, func(doc map[string]any) {
		downloadURL, ok := doc["download_url"].(string)
		if !ok {
			return
		}
		enc := tfregistry.EncodeUpstreamURL(downloadURL, principal.TenantID, principal.ProjectID)
		archivePath := fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/%s/%s/%s",
			namespace, typ, version, os_, arch, enc)
		doc["download_url"] = selfBaseURL(r) + archivePath
	})
}

// terraformProviderArchiveHandler serves a provider .zip through the cache.
// {enc} is the real download_url plus the requesting tenant/project and an
// expiry, encoded by terraformProviderDownloadMetaHandler. Deliberately not
// behind withTerraformAuth, unlike every other route here: a real
// `terraform init` never resends the registry's credentials to this URL
// (see tfregistry.EncodeUpstreamURL's doc), so the route authenticates off
// the signed token itself instead of a fresh Authorization header.
func terraformProviderArchiveHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r, upstreamURL, ok := withTerraformArchivePrincipal(w, r)
		if !ok {
			return
		}
		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "terraform",
			Name:      fmt.Sprintf("providers/%s/%s", r.PathValue("namespace"), r.PathValue("type")),
			Version:   r.PathValue("version"),
			Path:      upstreamURL,
		})
	}
}

// terraformModuleVersionsHandler live-proxies the module version list —
// same mutability reasoning as the provider equivalent.
func terraformModuleVersionsHandler(w http.ResponseWriter, r *http.Request) {
	upstreamURL := fmt.Sprintf("%s/%s/%s/%s/versions", terraformModulesUpstream,
		r.PathValue("namespace"), r.PathValue("name"), r.PathValue("system"))
	terraformProxyJSON(w, r, upstreamURL, nil)
}

// terraformModuleDownloadMetaHandler live-proxies the module download
// endpoint's real quirk: a 204 with the source location in an
// X-Terraform-Get response header, not a JSON body. The header's value
// follows go-getter's "module source" syntax (see Terraform's Module
// Sources docs) — a plain http(s) URL, but also possibly a forced getter
// (git::..., hg::..., s3::...) or an http(s) URL with a go-getter subdir
// suffix (url//subdir). Only the plain-URL case can be reduced to a single
// cacheable GET; the rest are passed through unrewritten so the client
// fetches them directly from their real source, bypassing the cache. This
// is a known gap: cachegate doesn't implement a go-getter-compatible
// fetcher (stdlib only, no new deps), so git/hg/S3/GCS-sourced modules and
// subdir-qualified archives are never cached.
func terraformModuleDownloadMetaHandler(w http.ResponseWriter, r *http.Request) {
	namespace, name, system, version := r.PathValue("namespace"), r.PathValue("name"), r.PathValue("system"), r.PathValue("version")
	principal := principalFrom(r)
	upstreamURL := fmt.Sprintf("%s/%s/%s/%s/%s/download", terraformModulesUpstream, namespace, name, system, version)

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		http.Error(w, "bad upstream request", http.StatusInternalServerError)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}

	source := resp.Header.Get("X-Terraform-Get")
	if terraformIsCacheableModuleSource(source) {
		enc := tfregistry.EncodeUpstreamURL(source, principal.TenantID, principal.ProjectID)
		archivePath := fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/%s/%s/%s",
			namespace, name, system, version, enc)
		source = selfBaseURL(r) + archivePath
	}
	w.Header().Set("X-Terraform-Get", source)
	w.WriteHeader(http.StatusNoContent)
}

// terraformIsCacheableModuleSource reports whether source is a plain
// http(s) URL cachegate can satisfy with a single GET — no forced getter
// prefix (git::, hg::, s3::, ...) and no go-getter "//subdir" suffix, both
// of which need a real go-getter implementation to resolve. See
// terraformModuleDownloadMetaHandler's doc for the gap this leaves.
func terraformIsCacheableModuleSource(source string) bool {
	if source == "" || strings.Contains(source, "::") {
		return false
	}
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return !strings.Contains(u.Path, "//")
}

// terraformModuleArchiveHandler serves a module source archive through the
// cache. {enc} is the real X-Terraform-Get value plus the requesting
// tenant/project and an expiry, encoded by
// terraformModuleDownloadMetaHandler — only ever set there when
// terraformIsCacheableModuleSource already confirmed it's a plain URL. Not
// behind withTerraformAuth — see terraformProviderArchiveHandler's doc for
// why.
func terraformModuleArchiveHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r, upstreamURL, ok := withTerraformArchivePrincipal(w, r)
		if !ok {
			return
		}
		serveArtifact(w, r, deps, registry.Artifact{
			Ecosystem: "terraform",
			Name:      fmt.Sprintf("modules/%s/%s/%s", r.PathValue("namespace"), r.PathValue("name"), r.PathValue("system")),
			Version:   r.PathValue("version"),
			Path:      upstreamURL,
		})
	}
}

// withTerraformArchivePrincipal authenticates an archive route off its
// {enc} path value itself, rather than a bearer token — see
// terraformProviderArchiveHandler's doc for why. Decodes {enc} (rejecting
// a missing, tampered, or expired token the same way withTerraformAuth
// rejects a bad bearer token), attaches the embedded tenant/project as an
// auth.Principal, and returns the request carrying it, plus the plain
// upstream URL — the caller uses that, not {enc} itself, as the
// registry.Artifact's Path; see tfregistry.Adapter.Fetch's doc for why
// the raw signed token can't double as the cache key. ok is false if a
// response was already written and the caller should stop.
func withTerraformArchivePrincipal(w http.ResponseWriter, r *http.Request) (req *http.Request, upstreamURL string, ok bool) {
	upstreamURL, tenantID, projectID, err := tfregistry.DecodeUpstreamURL(r.PathValue("enc"))
	if err != nil {
		http.Error(w, "invalid or expired archive token", http.StatusUnauthorized)
		return r, "", false
	}
	principal := auth.Principal{TenantID: tenantID, ProjectID: projectID}
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)), upstreamURL, true
}

// terraformProxyJSON fetches upstreamURL, optionally rewrites the decoded
// JSON document via rewrite, and writes it to w. A nil rewrite (or a
// rewrite/decode failure) falls back to the unmodified upstream body,
// matching npm.go/pypi.go's rewrite-failure fallback.
func terraformProxyJSON(w http.ResponseWriter, r *http.Request, upstreamURL string, rewrite func(doc map[string]any)) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		http.Error(w, "bad upstream request", http.StatusInternalServerError)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "upstream read failed", http.StatusBadGateway)
		return
	}

	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		w.Write(body)
		return
	}

	if rewrite != nil {
		if rewritten, ok := terraformRewriteJSON(body, rewrite); ok {
			body = rewritten
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

func terraformRewriteJSON(body []byte, rewrite func(doc map[string]any)) ([]byte, bool) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, false
	}
	rewrite(doc)
	rewritten, err := json.Marshal(doc)
	if err != nil {
		return nil, false
	}
	return rewritten, true
}
