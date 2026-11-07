package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
)

// Routes. Terraform registries are addressed by hostname, so the registry
// protocol routes live on the engine NewTerraformHostHandler builds (see
// terraform_host.go) and every request is first resolved to a registry by its
// Host. A hosted registry is served by Deps.TerraformHosted; the handlers in
// this file serve a mirror registry from that registry's own upstream and
// credential:
//
//	GET /terraform/providers/v1/{namespace}/{type}/versions                             -> terraformProviderVersionsHandler(deps)
//	GET /terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch}       -> terraformProviderDownloadMetaHandler(deps)
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc}  -> terraformMirrorArchiveHandler(deps, zip)    (self-authenticates off {enc})
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/shasums/{enc}      -> terraformMirrorArchiveHandler(deps, shasums)
//	GET /terraform/providers/v1/archive/{namespace}/{type}/{version}/signature/{enc}    -> terraformMirrorArchiveHandler(deps, signature)
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/versions                      -> terraformModuleVersionsHandler(deps)
//	GET /terraform/modules/v1/{namespace}/{name}/{system}/{version}/download            -> terraformModuleDownloadMetaHandler(deps)
//	GET /terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc}       -> terraformMirrorArchiveHandler(deps, module) (self-authenticates off {enc})
//
// {enc} is a signed token (registry/terraform.MirrorTarget) holding the
// upstream URL of the file, the tenant and an expiry, bound to the registry and
// to the address and version in the route.
//
// The `terraform login`/`tofu login` OAuth2 dance (login.v1) is implemented
// in terraform_oauth.go, not this file.

// withTerraformAuth requires a bearer token — what `terraform login` and
// static `credentials` blocks in .terraformrc send. The archive routes
// deliberately don't use it: Terraform sends no credentials to them. Terraform
// and OpenTofu send the token as a bearer credential only, never as Basic, and
// do not wait for a challenge; the 401 still names the scheme (RFC 6750 section
// 3) and uses the registry protocols' error shape.
func withTerraformAuth(tokens auth.TokenStore, resolver *PermissionResolver) gin.HandlerFunc {
	unauthorized := func(c *gin.Context, message string) {
		c.Header("WWW-Authenticate", terraformChallenge)
		terraformError(c, http.StatusUnauthorized, message)
	}
	return func(c *gin.Context) {
		token, ok := bearerToken(c.Request)
		if !ok || token == "" {
			unauthorized(c, "missing or malformed Authorization header")
			return
		}
		principal, err := tokens.VerifyToken(c.Request.Context(), token)
		if err != nil {
			unauthorized(c, "invalid or revoked token")
			return
		}
		resolvePrincipalPermissions(c.Request.Context(), resolver, &principal)
		setPrincipal(c, principal)
		c.Next()
	}
}

// terraformChallenge is the WWW-Authenticate value of a 401.
const terraformChallenge = `Bearer realm="kurra"`

// terraformMirrorAdapter builds the adapter for reg's own upstream. The URL was
// validated when the registry was written and again at dial time by the
// upstream HTTP client.
func terraformMirrorAdapter(deps Deps, reg registries.Registry) (*tfregistry.Adapter, bool) {
	if !tfregistry.ValidUpstream(reg.UpstreamURL) {
		return nil, false
	}
	a := tfregistry.NewForUpstream(reg.UpstreamURL, deps.UpstreamHTTPClient).WithRegistryID(reg.ID)
	if deps.TerraformAttestationRecorder != nil {
		a = a.WithAttestations(deps.TerraformAttestationRecorder)
	}
	return a, true
}

// terraformMirrorArtifact is the artifact a mirror fetches name through: scoped
// to the registry for the cache key and carrying the registry's own upstream
// credential.
func terraformMirrorArtifact(reg registries.Registry, name, version, path string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:            "terraform",
		Name:                 name,
		Version:              version,
		Path:                 path,
		RegistryID:           reg.ID,
		UpstreamCredentialID: reg.UpstreamCredentialID,
	}
}

// terraformMirrorFailure answers a metadata fetch that produced no response
// at all (an unresolvable credential included): 502 in the registry
// protocols' error shape.
func terraformMirrorFailure(c *gin.Context, art registry.Artifact, err error) {
	if errors.Is(err, cache.ErrCredentialUnavailable) {
		logCredentialUnavailable(c, art, err)
		terraformError(c, http.StatusBadGateway, "upstream credential unavailable")
		return
	}
	slog.WarnContext(c.Request.Context(), "terraform upstream fetch failed", "name", art.Name, "path", art.Path, "err", err)
	terraformError(c, http.StatusBadGateway, "upstream unavailable")
}

// terraformMirrorMetadata fetches art's metadata through the gateway:
// credentialed, rate limited against the upstream, coalesced and served stale
// when the upstream is down. It answers for every outcome but a 200 and
// returns false then: a missing document is a 404; an upstream that refused
// the credential is a 502, so a client does not take it for a bad kurra token.
func terraformMirrorMetadata(c *gin.Context, deps Deps, principal auth.Principal, adapter *tfregistry.Adapter, art registry.Artifact) (cache.MetadataResponse, bool) {
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		terraformMirrorFailure(c, art, err)
		return res, false
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res, true
	case http.StatusNotFound, http.StatusGone:
		terraformError(c, http.StatusNotFound, "not found")
	case http.StatusUnauthorized, http.StatusForbidden:
		slog.ErrorContext(c.Request.Context(), "terraform upstream refused the request", "name", art.Name, "path", art.Path, "tenant_id", principal.TenantID, "status", res.StatusCode)
		terraformError(c, http.StatusBadGateway, "upstream refused the request")
	default:
		slog.WarnContext(c.Request.Context(), "terraform upstream answered unexpectedly", "name", art.Name, "path", art.Path, "status", res.StatusCode)
		terraformError(c, http.StatusBadGateway, "upstream unavailable")
	}
	return res, false
}

// terraformMirrorServices resolves the provider and module services of the
// mirror's upstream from its discovery document, fetched like any other
// metadata (so it is cached and served stale). An upstream that has no
// discovery document (404) is taken to use the conventional /v1/providers and
// /v1/modules under its base URL; any other failure is a 502.
func terraformMirrorServices(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *tfregistry.Adapter) (*tfregistry.Adapter, bool) {
	art := terraformMirrorArtifact(reg, "", "", tfregistry.DiscoveryPath)
	res, err := deps.Gateway.FetchMetadataLiveStale(c.Request.Context(), principal, art, adapter)
	if err != nil {
		terraformMirrorFailure(c, art, err)
		return nil, false
	}
	var services tfregistry.Services
	switch res.StatusCode {
	case http.StatusOK:
		discoveryURL, err := adapter.MetadataURL(art)
		if err == nil {
			services, err = tfregistry.ParseDiscovery(res.Body, discoveryURL)
		}
		if err != nil {
			slog.WarnContext(c.Request.Context(), "terraform upstream discovery document unusable", "err", err)
			terraformError(c, http.StatusBadGateway, "upstream discovery document unusable")
			return nil, false
		}
	case http.StatusNotFound:
		services = adapter.DefaultServices()
	default:
		slog.WarnContext(c.Request.Context(), "terraform upstream discovery failed", "status", res.StatusCode)
		terraformError(c, http.StatusBadGateway, "upstream discovery unavailable")
		return nil, false
	}
	return adapter.WithServices(services.Providers, services.Modules), true
}

// checkTerraformMirrorDenied refuses a name whose namespace a hosted registry
// of the organisation reserves, and reports whether the request may continue.
// name is "namespace/type" for a provider and "namespace/name/system" for a
// module. It runs before any cache or upstream access, so a copy cached
// earlier, or a stale document, is not served either; a failed lookup refuses
// too (502). The reason does not say which registry or tenant reserved the
// name. Terraform addresses carry the registry's own host, so what the tenant
// has ever published to a hosted registry is not a reason to refuse here:
// only explicit reservations are.
func checkTerraformMirrorDenied(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, name string) bool {
	if deps.MirrorDenier == nil {
		return true
	}
	den, err := deps.MirrorDenier.MirrorDenied(c.Request.Context(), principal.TenantID, ecosystem.Terraform, name, reg.Addressing)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "terraform mirror deny lookup failed", "name", name, "err", err)
		terraformError(c, http.StatusBadGateway, "could not check whether this namespace is reserved")
		return false
	}
	if den.Denied {
		terraformError(c, den.Status, reservedMessage(name))
		return false
	}
	return true
}

// terraformSegments reads route parameters that become part of upstream URLs
// and cache keys: lowercased (addresses are case-insensitive) and refused when
// they could be anything but a plain segment. Writes 404 and returns false
// otherwise.
func terraformSegments(c *gin.Context, names ...string) ([]string, bool) {
	out := make([]string, len(names))
	for i, name := range names {
		v := c.Param(name)
		if name != "version" && name != "os" && name != "arch" {
			v = strings.ToLower(v)
		}
		if !tfregistry.ValidSegment(v) {
			terraformError(c, http.StatusNotFound, "not found")
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

// terraformMirrorGate runs the checks every mirror request goes through before
// any cache or upstream access: the deny list, whether the ecosystem is
// enabled for the tenant, and the reputation gate.
func terraformMirrorGate(c *gin.Context, deps Deps, principal auth.Principal, reg registries.Registry, denyName string, art registry.Artifact) bool {
	if !checkTerraformMirrorDenied(c, deps, principal, reg, denyName) {
		return false
	}
	return checkEcosystemEnabled(c, deps, principal, art) && checkReputationGate(c, deps, principal, art)
}

// terraformProviderVersionsHandler serves the provider version list of a
// mirror, live-proxied from its upstream: mutable as new versions publish. The
// body carries no download URLs, so nothing needs rewriting.
//
// @Summary		Terraform provider versions
// @Description	Live-proxies the mirror registry's upstream provider version list, mutable
// @Description	as new versions publish; served stale when the upstream is down. A
// @Description	namespace reserved by a hosted registry is a 403, also when a copy is cached.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Success		200	{object}	object	"Terraform provider versions JSON document"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		404	{object}	object	"{errors: [message]}: no such provider"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/providers/v1/{namespace}/{type}/versions [get]
func terraformProviderVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		seg, ok := terraformSegments(c, "namespace", "type")
		if !ok {
			return
		}
		serveTerraformMirrorDocument(c, deps, tfregistry.ProviderName(seg[0], seg[1]), "", tfregistry.VersionsPath, seg[0]+"/"+seg[1], terraformHideBlocked(c, deps))
	}
}

// terraformModuleVersionsHandler serves the module version list of a mirror,
// live-proxied: same mutability reasoning as the provider equivalent.
//
// @Summary		Terraform module versions
// @Description	Live-proxies the mirror registry's upstream module version list, mutable as
// @Description	new versions publish; served stale when the upstream is down. A namespace
// @Description	reserved by a hosted registry is a 403, also when a copy is cached.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Module namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Target system (provider)"
// @Success		200	{object}	object	"Terraform module versions JSON document"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		404	{object}	object	"{errors: [message]}: no such module"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/modules/v1/{namespace}/{name}/{system}/versions [get]
func terraformModuleVersionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		seg, ok := terraformSegments(c, "namespace", "name", "system")
		if !ok {
			return
		}
		serveTerraformMirrorDocument(c, deps, tfregistry.ModuleName(seg[0], seg[1], seg[2]), "", tfregistry.VersionsPath, seg[0]+"/"+seg[1]+"/"+seg[2], terraformHideBlocked(c, deps))
	}
}

// serveTerraformMirrorDocument fetches the document name/version/path of the
// resolved mirror through the gate and the gateway and writes it as JSON, after
// rewrite (when not nil) has changed it. A rewrite that fails is a 502, never
// the upstream's own document.
func serveTerraformMirrorDocument(c *gin.Context, deps Deps, name, version, path, denyName string, rewrite func(adapter *tfregistry.Adapter, art registry.Artifact, doc map[string]any) error) {
	reg, principal := RegistryFrom(c), PrincipalFrom(c)
	art := terraformMirrorArtifact(reg, name, version, path)
	if !terraformMirrorGate(c, deps, principal, reg, denyName, art) {
		return
	}
	adapter, ok := terraformMirrorAdapter(deps, reg)
	if !ok {
		terraformError(c, http.StatusBadGateway, "mirror has no upstream")
		return
	}
	if adapter, ok = terraformMirrorServices(c, deps, principal, reg, adapter); !ok {
		return
	}
	res, ok := terraformMirrorMetadata(c, deps, principal, adapter, art)
	if !ok {
		return
	}
	body := res.Body
	if rewrite != nil {
		var err error
		if body, err = terraformRewriteJSON(body, func(doc map[string]any) error { return rewrite(adapter, art, doc) }); err != nil {
			slog.ErrorContext(c.Request.Context(), "terraform metadata rewrite failed", "name", name, "err", err)
			terraformError(c, http.StatusBadGateway, "upstream metadata could not be rewritten")
			return
		}
	}
	setStaleHeaders(c, res)
	c.Data(http.StatusOK, "application/json", body)
}

// terraformHideBlocked is the rewrite for a versions document that leaves the
// versions the blocklist blocks out of every "versions" array (the provider's
// own, and each module entry's). nil when there is no blocklist, so the
// document is served as the upstream sent it.
func terraformHideBlocked(c *gin.Context, deps Deps) func(*tfregistry.Adapter, registry.Artifact, map[string]any) error {
	if !deps.Gateway.HasBlocklist() {
		return nil
	}
	ctx, principal := c.Request.Context(), PrincipalFrom(c)
	return func(_ *tfregistry.Adapter, art registry.Artifact, doc map[string]any) error {
		art.Path = ""
		holders := []map[string]any{doc}
		if mods, ok := doc["modules"].([]any); ok {
			for _, m := range mods {
				if mm, ok := m.(map[string]any); ok {
					holders = append(holders, mm)
				}
			}
		}
		changed := false
		for _, h := range holders {
			entries, ok := h["versions"].([]any)
			if !ok {
				continue
			}
			versionOf := func(e any) string {
				m, _ := e.(map[string]any)
				v, _ := m["version"].(string)
				return v
			}
			var versions []string
			for _, e := range entries {
				if v := versionOf(e); v != "" {
					versions = append(versions, v)
				}
			}
			mark, _ := BlocklistMarks(ctx, deps.Gateway, principal, art, versions)
			if mark == nil {
				continue
			}
			kept := make([]any, 0, len(entries))
			for _, e := range entries {
				if mark(versionOf(e)) == "" {
					kept = append(kept, e)
				}
			}
			h["versions"] = kept
			changed = true
		}
		if !changed {
			return errTerraformUnchanged
		}
		return nil
	}
}

// errTerraformUnchanged is what a rewrite returns when it changed nothing, so
// the upstream's bytes are served as they came.
var errTerraformUnchanged = errors.New("terraform document unchanged")

func terraformRewriteJSON(body []byte, rewrite func(doc map[string]any) error) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if err := rewrite(doc); err != nil {
		if errors.Is(err, errTerraformUnchanged) {
			return body, nil
		}
		return nil, err
	}
	return json.Marshal(doc)
}

// terraformProviderDownloadMetaHandler serves a provider's download-metadata
// document of a mirror, rewriting download_url, shasums_url and
// shasums_signature_url to kurra's own archive routes: the zip, the SHA256SUMS
// file and its detached signature are cached and served through kurra. The
// locations are root-relative, so they resolve against the host the client
// asked and never depend on the Host header kurra saw, and each carries a token
// bound to the registry, address, version and platform. The rest of the
// document, signing_keys included, is the upstream's own: clients verify the
// signature against it.
//
// @Summary		Terraform provider download metadata
// @Description	Live-proxies the mirror registry's upstream download-metadata document, with
// @Description	download_url/shasums_url/shasums_signature_url rewritten to kurra's own
// @Description	archive routes. A namespace reserved by a hosted registry is a 403.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Provider namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Provider version"
// @Param			os			path	string	true	"Target OS"
// @Param			arch		path	string	true	"Target architecture"
// @Success		200	{object}	object	"Terraform provider download-metadata JSON document"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		404	{object}	object	"{errors: [message]}: no such provider version or platform"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/providers/v1/{namespace}/{type}/{version}/download/{os}/{arch} [get]
func terraformProviderDownloadMetaHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		seg, ok := terraformSegments(c, "namespace", "type", "version", "os", "arch")
		if !ok {
			return
		}
		namespace, typ, version, os_, arch := seg[0], seg[1], seg[2], seg[3], seg[4]
		principal, reg := PrincipalFrom(c), RegistryFrom(c)
		// A blocked version is refused here, with the reason, rather than at
		// the zip this document points at, as a module's download is.
		if deps.Gateway != nil {
			art := terraformMirrorArtifact(reg, tfregistry.ProviderName(namespace, typ), version, "download/"+os_+"/"+arch)
			if err := deps.Gateway.CheckBlocklist(c.Request.Context(), principal, art); err != nil {
				handleFetchError(c, deps, art, err)
				return
			}
		}
		target := func(kind string) tfregistry.MirrorTarget {
			t := tfregistry.MirrorTarget{Kind: kind, RegistryID: reg.ID, Namespace: namespace, Name: typ, Version: version}
			if kind == tfregistry.MirrorProviderZip {
				t.OS, t.Arch = os_, arch
			}
			return t
		}
		base := fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s", namespace, typ, url.PathEscape(version))
		locations := map[string]struct{ kind, path string }{
			"download_url":          {tfregistry.MirrorProviderZip, fmt.Sprintf("%s/%s/%s/", base, os_, arch)},
			"shasums_url":           {tfregistry.MirrorProviderShasums, base + "/shasums/"},
			"shasums_signature_url": {tfregistry.MirrorProviderSig, base + "/signature/"},
		}
		serveTerraformMirrorDocument(c, deps, tfregistry.ProviderName(namespace, typ), version, "download/"+os_+"/"+arch, namespace+"/"+typ,
			func(adapter *tfregistry.Adapter, art registry.Artifact, doc map[string]any) error {
				metaURL, err := adapter.MetadataURL(art)
				if err != nil {
					return err
				}
				for field, loc := range locations {
					raw, ok := doc[field].(string)
					if !ok {
						continue
					}
					upstream, err := terraformAbsoluteURL(metaURL, raw)
					if err != nil {
						return fmt.Errorf("%s: %w", field, err)
					}
					doc[field] = loc.path + tfregistry.EncodeMirrorURL(target(loc.kind), upstream, principal.TenantID, principal.OrganizationID)
				}
				return nil
			})
	}
}

// terraformAbsoluteURL resolves ref against base and requires the result to be
// an http(s) URL with a host and no credentials in it.
func terraformAbsoluteURL(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := b.Parse(ref)
	if err != nil {
		return "", err
	}
	if (r.Scheme != "http" && r.Scheme != "https") || r.Host == "" || r.User != nil {
		return "", errors.New("not an http(s) URL")
	}
	return r.String(), nil
}

// terraformModuleDownloadMetaHandler serves the module download endpoint of a
// mirror: always a 204 with the source in an X-Terraform-Get header, built from
// the upstream's own answer (its header, or the "location" of a JSON body) and
// nothing else of it: its body, and fields such as use_registry_credentials
// that would make OpenTofu send its credentials to another host, are never
// relayed. A relative source is resolved against the upstream's URL.
//
// The source follows go-getter's syntax: a plain http(s) archive URL, or a
// forced getter (git::, hg::, s3::, ...) or a URL with a "//subdirectory"
// suffix. Only a plain archive can be reduced to one cacheable GET. It is
// rewritten to kurra's own archive route, with ?archive=<type> (without it
// go-getter takes the extension-less URL for an HTML page and fails) and the
// source's own checksum, which clients verify. Any other source is passed to
// the client unchanged, to be fetched from its own host, unless the registry's
// module_passthrough setting is "block": then the module is a 502.
//
// @Summary		Terraform module download metadata
// @Description	Serves the mirror registry's upstream module download answer as a 204 with the
// @Description	source in X-Terraform-Get, rewritten to kurra's own archive route when it is a
// @Description	single cacheable http(s) archive. Any other source (git::, hg::, s3::, a
// @Description	"//subdir" suffix) is passed through unchanged and fetched by the client from
// @Description	its origin, or refused with a 502 when the registry's module_passthrough
// @Description	setting is block. A namespace reserved by a hosted registry is a 403.
// @Tags			terraform
// @Security		BearerAuth
// @Param			namespace	path	string	true	"Module namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Target system (provider)"
// @Param			version		path	string	true	"Module version"
// @Success		204	"source in the X-Terraform-Get response header"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		404	{object}	object	"{errors: [message]}: no such module version"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, its credential could not be resolved, or the source is not cacheable and passthrough is blocked"
// @Router			/terraform/modules/v1/{namespace}/{name}/{system}/{version}/download [get]
func terraformModuleDownloadMetaHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		seg, ok := terraformSegments(c, "namespace", "name", "system", "version")
		if !ok {
			return
		}
		namespace, name, system, version := seg[0], seg[1], seg[2], seg[3]
		principal, reg := PrincipalFrom(c), RegistryFrom(c)
		art := terraformMirrorArtifact(reg, tfregistry.ModuleName(namespace, name, system), version, tfregistry.ModuleDownloadPath)
		if !terraformMirrorGate(c, deps, principal, reg, namespace+"/"+name+"/"+system, art) {
			return
		}
		// A module whose source is not a cacheable archive (git, ...) is
		// fetched by the client from its own host, so this answer is the only
		// place kurra can refuse it.
		if deps.Gateway != nil {
			if err := deps.Gateway.CheckBlocklist(c.Request.Context(), principal, art); err != nil {
				handleFetchError(c, deps, art, err)
				return
			}
		}
		adapter, ok := terraformMirrorAdapter(deps, reg)
		if !ok {
			terraformError(c, http.StatusBadGateway, "mirror has no upstream")
			return
		}
		if adapter, ok = terraformMirrorServices(c, deps, principal, reg, adapter); !ok {
			return
		}
		res, ok := terraformMirrorMetadata(c, deps, principal, adapter, art)
		if !ok {
			return
		}
		var doc struct {
			Location string `json:"location"`
		}
		if err := json.Unmarshal(res.Body, &doc); err != nil || doc.Location == "" {
			terraformError(c, http.StatusBadGateway, "upstream module download answer unusable")
			return
		}

		source := doc.Location
		if archiveType := terraformModuleArchiveType(source); archiveType != "" && terraformIsCacheableModuleSource(source) {
			fetchURL, checksum := terraformStripGetterParams(source)
			tok := tfregistry.EncodeMirrorURL(tfregistry.MirrorTarget{
				Kind: tfregistry.MirrorModule, RegistryID: reg.ID,
				Namespace: namespace, Name: name, System: system, Version: version,
			}, fetchURL, principal.TenantID, principal.OrganizationID)
			source = fmt.Sprintf("/terraform/modules/v1/archive/%s/%s/%s/%s/%s?archive=%s", namespace, name, system, url.PathEscape(version), tok, archiveType)
			if checksum != "" {
				source += "&checksum=" + url.QueryEscape(checksum)
			}
		} else if registries.ModulePassthrough(reg.Settings) == registries.ModulePassthroughBlock {
			terraformError(c, http.StatusBadGateway, "this module's source cannot be cached by kurra, and this registry's "+registries.SettingModulePassthrough+" setting blocks sources that are fetched from their own host")
			return
		}
		setStaleHeaders(c, res)
		c.Header("X-Terraform-Get", source)
		c.AbortWithStatus(http.StatusNoContent)
	}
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

// terraformStripGetterParams removes the go-getter directives archive and
// checksum from source, which are for the client and not part of the file's
// own URL, and returns the checksum to hand on.
func terraformStripGetterParams(source string) (fetchURL, checksum string) {
	u, err := url.Parse(source)
	if err != nil {
		return source, ""
	}
	q := u.Query()
	checksum = q.Get("checksum")
	q.Del("archive")
	q.Del("checksum")
	u.RawQuery = q.Encode()
	return u.String(), checksum
}

// terraformIsCacheableModuleSource reports whether source is a plain http(s)
// URL kurra can satisfy with a single GET: no forced getter prefix (git::,
// hg::, s3::, ...) and no go-getter "//subdir" suffix, both of which need a
// real go-getter implementation to resolve.
func terraformIsCacheableModuleSource(source string) bool {
	if source == "" || strings.Contains(source, "::") {
		return false
	}
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	return !strings.Contains(u.Path, "//")
}

// terraformMirrorArchiveHandler serves a file of a mirror that a download
// metadata answer pointed at: a provider zip, its SHA256SUMS file or detached
// signature, or a module archive, through the cache. kind is the
// tfregistry.Mirror* kind the route is for.
//
// Not behind withTerraformAuth: a real `terraform init` never resends the
// registry's credentials to these URLs, so the route authenticates off the
// signed token in {enc} instead. The token is bound to the registry and to the
// address, version and platform in the route, so a URL edited to name another
// package, a token minted for another registry or kind of file, or one issued
// for another tenant is a 401, and the name the deny list is asked about is the
// one that is fetched. Rate limiting still applies; with no principal until
// {enc} is decoded, the handler checks it itself.
//
// The deny list is consulted before the cache, so a name reserved after the
// token was issued is a 403 and a cached copy is not served. HEAD answers with
// the exact Content-Length and fills the cache like a GET.
//
// @Summary		Fetch a provider zip of a Terraform mirror
// @Description	enc is a signed, short-lived download URL issued by the download-metadata
// @Description	endpoint for exactly this registry, address and version. It carries its own
// @Description	tenant identity, so this endpoint is authenticated by that signed URL rather
// @Description	than a bearer token like its siblings. The shasums, signature and module archive
// @Description	routes are served by the same handler (see openapi_terraform_doc.go).
// @Tags			terraform
// @Param			namespace	path	string	true	"Namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Version"
// @Param			os			path	string	true	"Operating system"
// @Param			arch		path	string	true	"Architecture"
// @Param			enc			path	string	true	"Signed upstream download URL"
// @Success		200	{file}		binary
// @Failure		307	"a GET on a registry whose delivery mode is redirect: Location is a short-lived presigned storage URL (Cache-Control no-store)"
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/{os}/{arch}/{enc} [get]
func terraformMirrorArchiveHandler(deps Deps, kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		reg := RegistryFrom(c)

		// The module route names its package :name, a provider route :type.
		nameParam := "type"
		params := []string{"namespace", nameParam, "version"}
		switch kind {
		case tfregistry.MirrorModule:
			nameParam = "name"
			params = []string{"namespace", nameParam, "system", "version"}
		case tfregistry.MirrorProviderZip:
			params = append(params, "os", "arch")
		}
		seg, ok := terraformSegments(c, params...)
		if !ok {
			return
		}
		target := tfregistry.MirrorTarget{Kind: kind, RegistryID: reg.ID, Namespace: seg[0], Name: seg[1]}
		var name, denyName string
		if kind == tfregistry.MirrorModule {
			target.System, target.Version = seg[2], seg[3]
			name = tfregistry.ModuleName(seg[0], seg[1], seg[2])
			denyName = seg[0] + "/" + seg[1] + "/" + seg[2]
		} else {
			target.Version = seg[2]
			name = tfregistry.ProviderName(seg[0], seg[1])
			denyName = seg[0] + "/" + seg[1]
			if kind == tfregistry.MirrorProviderZip {
				target.OS, target.Arch = seg[3], seg[4]
			}
		}

		upstreamURL, tenantID, organizationID, err := tfregistry.DecodeMirrorURL(target, c.Param("enc"))
		if err != nil || tenantID != reg.TenantID {
			c.String(http.StatusUnauthorized, "invalid or expired archive token")
			return
		}
		principal := auth.Principal{TenantID: tenantID, OrganizationID: organizationID}
		setPrincipal(c, principal)
		if !terraformUpstreamAccess(c, deps, reg) {
			return
		}
		allowed, release := checkTenantRateLimit(c, deps, principal, writeRateLimited)
		if !allowed {
			return
		}
		defer release()

		art := terraformMirrorArtifact(reg, name, target.Version, upstreamURL)
		if kind == tfregistry.MirrorProviderZip {
			art.Platform = target.OS + "_" + target.Arch
		}
		// The object lives under the registry's own prefix, so removing the
		// registry removes it.
		art.StorageKey = registries.MirrorPrefix(reg) + registry.Artifact{Ecosystem: art.Ecosystem, Name: name, Version: art.Version, Path: upstreamURL}.CacheKey()

		if !checkTerraformMirrorDenied(c, deps, principal, reg, denyName) || !checkEcosystemEnabled(c, deps, principal, art) {
			return
		}
		adapter, ok := terraformMirrorAdapter(deps, reg)
		if !ok {
			terraformError(c, http.StatusBadGateway, "mirror has no upstream")
			return
		}
		// A file not cached yet needs the registry's services: a provider zip is
		// verified against its SHA256SUMS, and the minimum release age reads a
		// version's publish time from the version's document, whichever file of
		// the version is asked for. A hit needs no upstream.
		if cached, err := deps.Gateway.ExistsDirect(c.Request.Context(), principal, art); err == nil && !cached {
			if adapter, ok = terraformMirrorServices(c, deps, principal, reg, adapter); !ok {
				return
			}
		}
		if c.Request.Method == http.MethodHead {
			serveTerraformMirrorHead(c, deps, principal, art, adapter)
			return
		}
		// Provider zips and module archives may redirect; SHA256SUMS and
		// their signatures always stream.
		class := registries.RouteMetadata
		if kind == tfregistry.MirrorProviderZip || kind == tfregistry.MirrorModule {
			class = registries.RouteArtifact
		}
		serveArtifactWithAdapter(c, deps, art, adapter, class)
	}
}

// serveTerraformMirrorHead answers a HEAD for a mirror file with the exact
// Content-Length a GET would stream: from metadata when it is cached, else by
// fetching it through the cache as for a GET, so it is cached afterwards.
func serveTerraformMirrorHead(c *gin.Context, deps Deps, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) {
	if !checkEcosystemEnabled(c, deps, principal, art) || !checkReputationGate(c, deps, principal, art) {
		return
	}
	if writeHeadFromStat(c, deps, principal, art, adapter) {
		return
	}
	rc, _, err := deps.Gateway.FetchWithAdapter(c.Request.Context(), principal, art, adapter)
	if !handleFetchError(c, deps, art, err) {
		return
	}
	defer func() { _ = rc.Close() }()
	writeHeadForStream(c, rc)
}
