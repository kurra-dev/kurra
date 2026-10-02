package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
)

// terraformProvidersUpstream and terraformModulesUpstream point at the
// public Terraform Registry. Vars, not consts, so tests can point them at a
// fake server (see maven.go's mavenUpstream for the same pattern).
var (
	terraformProvidersUpstream = "https://registry.terraform.io/v1/providers"
	terraformModulesUpstream   = "https://registry.terraform.io/v1/modules"
)

// terraformMetadataMaxBytes caps a buffered metadata response (UP-TF-02). The
// 8 MiB figure is the plan's, not measured against a real registry (UNVERIFIED).
// A var so tests can lower it.
var terraformMetadataMaxBytes int64 = 8 << 20

// publishedModuleMarkerPrefix is an unexported copy of
// enterprise/tfmodulepublish.PublishedModuleMarkerPrefix's own value —
// internal/api can't import an enterprise-tagged package (the OSS build
// must still compile), and this is small/self-contained enough that
// duplicating it beats inventing a shared seam just for one constant
// (same call npm/maven/cargo/pypi's own small helpers already made
// against their enterprise twins). See terraformModuleArchiveHandler's
// doc for how this is used.
const publishedModuleMarkerPrefix = "kurra-published-module:"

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
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/shasums/{enc}      -> terraformProviderVerificationFileHandler(deps) (self-authenticates off {enc} — same as above)
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/signature/{enc}    -> terraformProviderVerificationFileHandler(deps) (self-authenticates off {enc} — same as above)
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/versions                      -> withTerraformAuth(terraformModuleVersionsHandler(deps))
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download            -> withTerraformAuth(terraformModuleDownloadMetaHandler(deps))
//	GET /terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}       -> terraformModuleArchiveHandler(deps)    (self-authenticates off {enc} — see its doc)
//
// {enc} is an EncodeUpstreamURL-encoded upstream archive URL plus the
// requesting tenant and an expiry — see registry/terraform's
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
func withTerraformAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	return withToken(tokens, resolver, bearerToken)
}

// terraformDiscoveryHandler serves /.well-known/terraform.json, pointing
// the providers.v1/modules.v1 service identifiers — and, for `terraform
// login`/`tofu login`, login.v1 — at kurra's own routes. Deliberately
// not behind withTerraformAuth: real registries serve discovery
// unauthenticated, since it's how the CLI learns where to send credentials
// in the first place. login.v1's URLs are built from the request itself
// (SelfBaseURL), not hardcoded, so this works behind whatever host/port
// it's actually reached on — see terraform_oauth.go for the login flow
// these point at. No logout.v1: see terraform_oauth.go's doc for why.
//
// @Summary		Terraform service discovery
// @Description	https://developer.hashicorp.com/terraform/internals/remote-service-discovery.
// @Description	Unauthenticated by design: it's how the CLI learns where to send
// @Description	credentials in the first place.
// @Tags			terraform
// @Success		200	{object}	object	"providers.v1/modules.v1/login.v1 service discovery document"
// @Router			/.well-known/terraform.json [get]
func terraformDiscoveryHandler(c *gin.Context) {
	base := SelfBaseURL(c)
	c.JSON(http.StatusOK, gin.H{
		"providers.v1": "/terraform/providers/v1/",
		"modules.v1":   "/terraform/modules/v1/",
		"login.v1": gin.H{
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
//
// @Summary		Terraform provider versions
// @Description	Live-proxies registry.terraform.io's provider version list, mutable
// @Description	as new versions publish.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Success		200	{object}	object	"Terraform provider versions JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/terraform/providers/v1/{namespace}/{type}/versions [get]
func terraformProviderVersionsHandler(c *gin.Context) {
	upstreamURL := fmt.Sprintf("%s/%s/%s/versions", terraformProvidersUpstream, c.Param("namespace"), c.Param("type"))
	terraformProxyJSON(c, upstreamURL, nil)
}

// terraformProviderDownloadMetaHandler live-proxies a provider's
// download-metadata document, rewriting download_url, shasums_url, and
// shasums_signature_url to kurra's own archive routes — the SHASUMS file
// and its detached signature get cached and served through kurra exactly
// like the provider zip itself (registry.Artifact.Platform left empty
// for these two, since they cover every platform of a version, not one —
// see terraformProviderVerificationFileHandler's doc), not just consumed
// internally for registry/terraform.Adapter's own signature verification.
//
// @Summary		Terraform provider download metadata
// @Description	Live-proxies registry.terraform.io's download-metadata document, with
// @Description	download_url/shasums_url/shasums_signature_url rewritten to kurra's own
// @Description	archive routes.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Provider version"
// @Param			os			path	string	true	"Target OS"
// @Param			arch		path	string	true	"Target architecture"
// @Success		200	{object}	object	"Terraform provider download-metadata JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch} [get]
func terraformProviderDownloadMetaHandler(c *gin.Context) {
	namespace, typ := c.Param("namespace"), c.Param("type")
	version, os_, arch := c.Param("version"), c.Param("os"), c.Param("arch")
	principal := PrincipalFrom(c)
	base := SelfBaseURL(c)

	upstreamURL := fmt.Sprintf("%s/%s/%s/%s/download/%s/%s", terraformProvidersUpstream, namespace, typ, version, os_, arch)

	terraformProxyJSON(c, upstreamURL, func(doc map[string]any) {
		if downloadURL, ok := doc["download_url"].(string); ok {
			enc := tfregistry.EncodeUpstreamURL(downloadURL, principal.TenantID)
			doc["download_url"] = base + fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/%s/%s/%s",
				namespace, typ, version, os_, arch, enc)
		}
		if shasumsURL, ok := doc["shasums_url"].(string); ok {
			enc := tfregistry.EncodeUpstreamURL(shasumsURL, principal.TenantID)
			doc["shasums_url"] = base + fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/shasums/%s",
				namespace, typ, version, enc)
		}
		if sigURL, ok := doc["shasums_signature_url"].(string); ok {
			enc := tfregistry.EncodeUpstreamURL(sigURL, principal.TenantID)
			doc["shasums_signature_url"] = base + fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s/signature/%s",
				namespace, typ, version, enc)
		}
	})
}

// terraformProviderArchiveHandler serves a provider .zip through the cache.
// {enc} is the real download_url plus the requesting tenant and an
// expiry, encoded by terraformProviderDownloadMetaHandler. Deliberately not
// behind withTerraformAuth, unlike every other route here: a real
// `terraform init` never resends the registry's credentials to this URL
// (see tfregistry.EncodeUpstreamURL's doc), so the route authenticates off
// the signed token itself instead of a fresh Authorization header. Rate
// limiting still applies — it just can't be TenantRateLimit middleware in
// front of the route (no principal exists until {enc} is decoded below), so
// the handler calls checkTenantRateLimit itself once it has one.
//
// @Summary		Fetch a Terraform provider archive
// @Description	enc is a signed, short-lived download URL issued by the download-metadata
// @Description	endpoint above. It carries its own tenant identity, so this endpoint is
// @Description	authenticated by that signed URL rather than a bearer token like its
// @Description	siblings.
// @Tags			terraform
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Provider version"
// @Param			os			path	string	true	"Target OS"
// @Param			arch		path	string	true	"Target architecture"
// @Param			enc			path	string	true	"Signed upstream archive URL"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc} [get]
func terraformProviderArchiveHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		upstreamURL, ok := withTerraformArchivePrincipal(c)
		if !ok {
			return
		}
		allowed, release := checkTenantRateLimit(c, deps, PrincipalFrom(c), writeRateLimited)
		if !allowed {
			return
		}
		defer release()
		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "terraform",
			Name:      fmt.Sprintf("providers/%s/%s", c.Param("namespace"), c.Param("type")),
			Version:   c.Param("version"),
			Path:      upstreamURL,
			// The route already carries os/arch as real path params —
			// see registry.Artifact.Platform's doc for why this is worth
			// capturing here instead of leaving a catalog reader to guess
			// it back out of upstreamURL.
			Platform: fmt.Sprintf("%s_%s", c.Param("os"), c.Param("arch")),
		})
	}
}

// terraformProviderVerificationFileHandler serves a provider version's
// SHASUMS file or its detached GPG signature through the cache — same
// {enc}-self-authenticated, rate-limited shape as
// terraformProviderArchiveHandler above (see its doc for why), registered
// for both the "shasums" and "signature" literal route segments since
// serving either is otherwise identical: the real distinguishing content
// is entirely in {enc}'s decoded upstream URL, not anything this handler
// needs to branch on itself.
//
// Platform is deliberately left empty, unlike the zip archive route:
// one SHASUMS/signature pair covers every platform of a version, not
// one — registry.Artifact.Platform's doc. registry/terraform.Adapter's
// plain Fetch fallback (no signature verification of its own — these
// files *are* the verification data) serves them, same as it already
// does for anything that isn't a Platform-carrying provider archive.
//
// @Summary		Fetch a Terraform provider's SHASUMS file or its detached GPG signature
// @Description	enc is a signed, short-lived download URL issued by the download-metadata
// @Description	endpoint above. It carries its own tenant identity, so this endpoint is
// @Description	authenticated by that signed URL rather than a bearer token like its
// @Description	siblings.
// @Tags			terraform
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Provider version"
// @Param			enc			path	string	true	"Signed upstream SHASUMS/signature URL"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/shasums/{enc} [get]
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/signature/{enc} [get]
func terraformProviderVerificationFileHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		upstreamURL, ok := withTerraformArchivePrincipal(c)
		if !ok {
			return
		}
		allowed, release := checkTenantRateLimit(c, deps, PrincipalFrom(c), writeRateLimited)
		if !allowed {
			return
		}
		defer release()
		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "terraform",
			Name:      fmt.Sprintf("providers/%s/%s", c.Param("namespace"), c.Param("type")),
			Version:   c.Param("version"),
			Path:      upstreamURL,
		})
	}
}

// terraformModuleVersionsHandler live-proxies the module version list —
// same mutability reasoning as the provider equivalent.
//
// @Summary		Terraform module versions
// @Description	Live-proxies registry.terraform.io's module version list, mutable as
// @Description	new versions publish.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Module namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Target system (provider)"
// @Success		200	{object}	object	"Terraform module versions JSON document"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/terraform/modules/v1/{namespace}/{name}/{system}/versions [get]
func terraformModuleVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		namespace, name, system := c.Param("namespace"), c.Param("name"), c.Param("system")

		// Try a tenant's own uploaded module first (an enterprise-only
		// capability — see TerraformModulePublishExtension), falling
		// through to the mirror only if nothing's been uploaded by this
		// namespace/name/system.
		if deps.TerraformModulePublish != nil && deps.TerraformModulePublish.ServeVersions(c, PrincipalFrom(c), namespace, name, system) {
			return
		}

		upstreamURL := fmt.Sprintf("%s/%s/%s/%s/versions", terraformModulesUpstream, namespace, name, system)
		terraformProxyJSON(c, upstreamURL, nil)
	}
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
// is a known gap: kurra doesn't implement a go-getter-compatible
// fetcher (stdlib only, no new deps), so git/hg/S3/GCS-sourced modules and
// subdir-qualified archives are never cached.
//
// @Summary		Terraform module download metadata
// @Description	Live-proxies registry.terraform.io's download endpoint: a 204 with the
// @Description	source in X-Terraform-Get, rewritten to kurra's own archive route when
// @Description	it's a single cacheable http(s) URL. A source that uses a forced getter
// @Description	prefix (git::, hg::, s3::, ...) or a go-getter "//subdir" suffix is
// @Description	passed through unrewritten and fetched directly from its origin,
// @Description	bypassing the cache, a known limitation.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Module namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Target system (provider)"
// @Param			version		path	string	true	"Module version"
// @Success		204	"source in the X-Terraform-Get response header"
// @Failure		502	{string}	string	"upstream unavailable"
// @Router			/terraform/modules/v1/{namespace}/{name}/{system}/{version}/download [get]
func terraformModuleDownloadMetaHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		namespace, name, system, version := c.Param("namespace"), c.Param("name"), c.Param("system"), c.Param("version")
		principal := PrincipalFrom(c)

		// Try a tenant's own uploaded module first — see
		// terraformModuleVersionsHandler's identical fallthrough above.
		if deps.TerraformModulePublish != nil && deps.TerraformModulePublish.ServeDownloadMeta(c, principal, namespace, name, system, version) {
			return
		}

		upstreamURL := fmt.Sprintf("%s/%s/%s/%s/%s/download", terraformModulesUpstream, namespace, name, system, version)

		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, upstreamURL, nil)
		if err != nil {
			c.String(http.StatusInternalServerError, "bad upstream request")
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			c.String(http.StatusBadGateway, "upstream unavailable")
			return
		}
		defer func() { _ = resp.Body.Close() }()

		source, status := terraformModuleSource(resp, upstreamURL)
		if status != http.StatusOK {
			c.String(status, "upstream module download failed")
			return
		}
		// Without ?archive=<type> go-getter treats the extension-less URL
		// as an HTML page and fails (UP-TF-04), so a source whose type
		// can't be told is passed through rather than guessed at.
		if archiveType := terraformModuleArchiveType(source); archiveType != "" && terraformIsCacheableModuleSource(source) {
			enc := tfregistry.EncodeUpstreamURL(source, principal.TenantID)
			archivePath := fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/%s/%s/%s?archive=%s",
				namespace, name, system, version, enc, archiveType)
			source = SelfBaseURL(c) + archivePath
		}
		c.Header("X-Terraform-Get", source)
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// terraformModuleSourceBodyLimit caps the upstream download body read
// for a JSON "location".
const terraformModuleSourceBodyLimit = 64 << 10

// terraformModuleSource extracts the module source from an upstream
// download response: X-Terraform-Get on a 204 or 200, else a 200 body's
// JSON "location" resolved against upstreamURL. The body itself is never
// relayed: OpenTofu >=1.12 sends kurra's token to "location" when an
// upstream adds "use_registry_credentials" (UP-TF-20). status is 200 on
// success, else the status to answer with (404 stays 404, else 502).
func terraformModuleSource(resp *http.Response, upstreamURL string) (source string, status int) {
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
	case http.StatusNotFound:
		return "", http.StatusNotFound
	default:
		return "", http.StatusBadGateway
	}
	if source = resp.Header.Get("X-Terraform-Get"); source != "" {
		return source, http.StatusOK
	}
	if resp.StatusCode != http.StatusOK {
		return "", http.StatusBadGateway
	}
	var doc struct {
		Location string `json:"location"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, terraformModuleSourceBodyLimit)).Decode(&doc); err != nil || doc.Location == "" {
		return "", http.StatusBadGateway
	}
	base, err := url.Parse(upstreamURL)
	if err != nil {
		return "", http.StatusBadGateway
	}
	loc, err := base.Parse(doc.Location)
	if err != nil {
		return "", http.StatusBadGateway
	}
	return loc.String(), http.StatusOK
}

// terraformArchiveExts are the go-getter archive types, longest first so
// "tar.gz" wins over "gz".
var terraformArchiveExts = []string{"tar.gz", "tar.bz2", "tar.xz", "tar.zst", "tgz", "tbz2", "txz", "zip", "gz", "bz2", "xz", "zst"}

// terraformModuleArchiveType returns the go-getter archive type for an
// upstream source URL: its own ?archive= hint, else its path extension, else "".
func terraformModuleArchiveType(source string) string {
	u, err := url.Parse(source)
	if err != nil {
		return ""
	}
	if hint := u.Query().Get("archive"); hint != "" && hint != "false" {
		return url.QueryEscape(hint)
	}
	p := strings.ToLower(u.Path)
	for _, ext := range terraformArchiveExts {
		if strings.HasSuffix(p, "."+ext) {
			return ext
		}
	}
	return ""
}

// terraformIsCacheableModuleSource reports whether source is a plain
// http(s) URL kurra can satisfy with a single GET — no forced getter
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
// tenant and an expiry, encoded by
// terraformModuleDownloadMetaHandler — only ever set there when
// terraformIsCacheableModuleSource already confirmed it's a plain URL. Not
// behind withTerraformAuth — see terraformProviderArchiveHandler's doc for
// why.
//
// @Summary		Fetch a Terraform module source archive
// @Description	enc is a signed, short-lived download URL issued by the download-metadata
// @Description	endpoint above. It carries its own tenant identity, so this endpoint is
// @Description	authenticated by that signed URL rather than a bearer token like its
// @Description	siblings.
// @Tags			terraform
// @Param			namespace	path	string	true	"Module namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Target system (provider)"
// @Param			version		path	string	true	"Module version"
// @Param			enc			path	string	true	"Signed upstream source URL"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Router			/terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc} [get]
func terraformModuleArchiveHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		// {enc} is decoded the same way regardless of mirror-vs-published
		// origin — real signature verification, real short expiry, same
		// as every other archive route here. A tenant's own uploaded
		// module has no upstream URL to sign, so ServeDownloadMeta signs
		// publishedModuleMarkerPrefix + its own coordinates instead (see
		// tfmodulepublish's doc) — recognized here by that prefix, before
		// falling through to the mirror's own upstream-URL fetch. This
		// still gets the full protection a real signed/expiring/tenant-
		// bound token gives (see tfregistry.EncodeUpstreamURL's doc): a
		// forged or expired token is rejected identically either way.
		upstreamURL, ok := withTerraformArchivePrincipal(c)
		if !ok {
			return
		}
		principal := PrincipalFrom(c)
		allowed, release := checkTenantRateLimit(c, deps, principal, writeRateLimited)
		if !allowed {
			return
		}
		defer release()

		if strings.HasPrefix(upstreamURL, publishedModuleMarkerPrefix) && deps.TerraformModulePublish != nil {
			namespace, name, system, version := c.Param("namespace"), c.Param("name"), c.Param("system"), c.Param("version")
			if deps.TerraformModulePublish.ServeArchive(c, principal, namespace, name, system, version) {
				return
			}
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		serveArtifact(c, deps, registry.Artifact{
			Ecosystem: "terraform",
			Name:      fmt.Sprintf("modules/%s/%s/%s", c.Param("namespace"), c.Param("name"), c.Param("system")),
			Version:   c.Param("version"),
			Path:      upstreamURL,
		})
	}
}

// withTerraformArchivePrincipal authenticates an archive route off its
// {enc} path value itself, rather than a bearer token — see
// terraformProviderArchiveHandler's doc for why. Decodes {enc} (rejecting
// a missing, tampered, or expired token the same way withTerraformAuth
// rejects a bad bearer token), attaches the embedded tenant as an
// auth.Principal — the caller uses the returned upstream URL, not {enc}
// itself, as the registry.Artifact's Path; see tfregistry.Adapter.Fetch's
// doc for why the raw signed token can't double as the cache key. ok is
// false if a response was already written and the caller should stop.
func withTerraformArchivePrincipal(c *gin.Context) (upstreamURL string, ok bool) {
	upstreamURL, tenantID, err := tfregistry.DecodeUpstreamURL(c.Param("enc"))
	if err != nil {
		c.String(http.StatusUnauthorized, "invalid or expired archive token")
		return "", false
	}
	setPrincipal(c, auth.Principal{TenantID: tenantID})
	return upstreamURL, true
}

// terraformProxyJSON fetches upstreamURL, optionally rewrites the decoded
// JSON document via rewrite, and writes it to c. A nil rewrite (or a
// rewrite/decode failure) falls back to the unmodified upstream body,
// matching npm.go/pypi.go's rewrite-failure fallback.
func terraformProxyJSON(c *gin.Context, upstreamURL string, rewrite func(doc map[string]any)) {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		c.String(http.StatusInternalServerError, "bad upstream request")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := registry.ReadAllBounded(resp.Body, resp.ContentLength, terraformMetadataMaxBytes)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "terraform metadata read failed", "url", upstreamURL, "err", err)
		c.String(http.StatusBadGateway, "upstream read failed")
		return
	}

	if resp.StatusCode != http.StatusOK {
		c.Data(resp.StatusCode, "", body)
		return
	}

	if rewrite != nil {
		if rewritten, ok := terraformRewriteJSON(body, rewrite); ok {
			body = rewritten
		}
	}

	c.Data(http.StatusOK, "application/json", body)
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
