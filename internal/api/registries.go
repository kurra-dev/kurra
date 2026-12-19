package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const (
	maxRegistryDisplayNameLen = 100
	maxRegistryUpstreamURLLen = 2048
)

// immutableRegistryFields are rejected on update: lockfiles record a
// registry's URL, so what forms it can never change. A hostname-addressed
// registry keeps its platform hostname for life and gains others, so its
// primary hostname is changed with the hostname field instead.
var immutableRegistryFields = []string{"slug", "ecosystem", "kind", "addressing"}

type createRegistryRequest struct {
	Ecosystem string `json:"ecosystem"`
	Kind      string `json:"kind"` // "mirror" | "hosted"
	// Slug names the registry for good; for a hostname-addressed registry it
	// also makes its platform hostname, <slug>.<registry base domain>. It is
	// required unless hostname is given, which derives it: the hostname with
	// its dots turned to hyphens.
	Slug string `json:"slug"`
	// Hostname is the host a docker, terraform or OCI helm registry is
	// reached on, such as docker.example.com. It becomes the registry's
	// primary hostname; the platform hostname is created too and keeps
	// serving. A name under the registry base domain must be one label.
	// Any other name must be one the deployment can verify (a CNAME to the
	// platform hostname and the tenant's TXT record) and counts against the
	// registry's custom hostname limit.
	Hostname    string `json:"hostname,omitempty"`
	DisplayName string `json:"display_name,omitempty"` // defaults to the slug
	// Settings is kind- and ecosystem-specific. A hosted PyPI, npm or Maven
	// registry accepts "attestations": "ignore", "accept" (the default) or
	// "require-valid", and "attestation_publishers", a list of patterns ("*"
	// matches any run of characters) of which the signer of a bundle must
	// match one, else the bundle is recorded as failed; the signer is the
	// workflow its certificate names, else its source repository, else its
	// subject. Changing the list is audited. A Docker mirror accepts "blob_fetch_mode":
	// "cache_first", the only mode: a layer is downloaded and checked against
	// policy before it is served. The retired "direct" is still accepted and
	// means the same; a mirror that stores it reports "cache_first". A Helm
	// registry accepts "oci": true, which gives it a hostname for helm push
	// and helm pull oci:// (without it the registry is a path-addressed
	// classic chart repository at /helm/{slug}/ only; either way a hosted
	// registry has the classic repository), and, when hosted,
	// "gc_grace_hours", "untagged_retention_days" and "signature_policy":
	// "verify" (the default) refuses a chart whose provenance (.prov) file does
	// not verify against the keys registered on the registry or does not state
	// the chart's digest, and "require" also refuses a chart without a verified
	// provenance file. A classic Helm mirror
	// (a mirror without "oci") accepts "merge_pruned_versions": true, which
	// makes its index also list cached versions the upstream no longer
	// lists, and "chart_hosts", a list of other hosts the upstream's index may
	// point chart downloads at; both changes are audited.
	//
	// Any other key is a 422 naming it, on every ecosystem and kind. A Terraform
	// mirror accepts "module_passthrough": "allow" (the default) or "block". An apt
	// or RPM mirror accepts "osv_release", the OSV release its packages are matched
	// against, such as "Debian:12". A hosted RPM registry accepts "signing": "none"
	// (the default) or "tenant"; a hosted apt registry also "architectures",
	// "origin", "label" and "valid_until_days". An apk mirror accepts "branches",
	// "repositories" and "architectures"; a hosted apk registry "repositories",
	// "architectures" and "signing". Cargo, NuGet, Go, Composer and RubyGems
	// registries, and mirrors of npm, PyPI and Maven, accept no setting but
	// delivery_mode.
	//
	// Every registry accepts "delivery_mode": "proxy" (artifact bytes stream
	// through kurra) or "redirect" (a GET for a large artifact file — a blob,
	// wheel, tarball, jar, crate, zip, package — answers 307 to a short-lived
	// presigned URL on the tenant's storage; metadata, checksums, HEAD and
	// small files still stream). Without it the registry inherits the
	// tenant's (or organization's) delivery_mode, else proxy. Redirect is
	// refused for registries whose clients can't follow it (apk, classic
	// Helm), and is used only when the tenant's storage can presign;
	// delivery_capability and delivery on the response say what applies.
	// Changes are audited.
	Settings map[string]any `json:"settings,omitempty"`
	// UpstreamURL is required for a mirror and not allowed for a hosted registry.
	UpstreamURL string `json:"upstream_url,omitempty"`
	// UpstreamCredentialID names an upstream credential of this tenant.
	UpstreamCredentialID string `json:"upstream_credential_id,omitempty"`
	// RetentionDays is how long the registry stays restorable after it is
	// removed (1 to 3650, default 30).
	RetentionDays *int `json:"retention_days,omitempty"`
	// StrictMode is for hosted registries only. On (the default): only
	// names a reservation of the registry covers can be published.
	StrictMode *bool `json:"strict_mode,omitempty"`
} //@name CreateRegistryRequest

// updateRegistryRequest changes only the fields present. Slug, ecosystem,
// kind and addressing are immutable; sending any of them is a 422.
type updateRegistryRequest struct {
	// Hostname makes another host the primary hostname of a docker, terraform
	// or OCI helm registry, adding it first when the registry does not hold
	// it. The previous primary keeps serving. It must be the only field of the
	// request, and confirm_hostname_change must repeat it: clients and
	// lockfiles record the address.
	Hostname              *string `json:"hostname,omitempty"`
	ConfirmHostnameChange string  `json:"confirm_hostname_change,omitempty"`
	DisplayName           *string `json:"display_name,omitempty"`
	// Settings replaces the settings object; see createRegistryRequest. A key its ecosystem does not accept for the registry's kind is a 422, even one the registry already holds.
	Settings map[string]any `json:"settings,omitempty"`
	// UpstreamURL changes a mirror's upstream.
	UpstreamURL *string `json:"upstream_url,omitempty"`
	// UpstreamCredentialID changes the credential reference; an empty
	// string detaches it.
	UpstreamCredentialID *string `json:"upstream_credential_id,omitempty"`
	// RetentionDays changes the restore window (1 to 3650).
	RetentionDays *int `json:"retention_days,omitempty"`
	// StrictMode turns strict mode on or off for a hosted registry. On is
	// the default: only names a reservation of the registry covers can be
	// published.
	StrictMode *bool `json:"strict_mode,omitempty"`
} //@name UpdateRegistryRequest

func validationFailure(c *gin.Context, field, message string) {
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, field+" "+message,
		FieldError{Field: field, Message: message})
}

// checkRegistrySettings writes a 422 naming the offending setting and returns
// false when the ecosystem does not accept settings. Any other error is not
// the caller's doing: it writes a 500 and returns false.
func checkRegistrySettings(c *gin.Context, eco ecosystem.Ecosystem, kind registries.Kind, settings map[string]any) bool {
	err := registries.ValidateSettings(eco, kind, settings)
	if err == nil {
		return true
	}
	var bad *registries.SettingsError
	if !errors.As(err, &bad) {
		WriteInternalError(c, err, "validate registry settings")
		return false
	}
	validationFailure(c, "settings."+bad.Key, bad.Message)
	return false
}

// writeRegistryError maps the store's sentinel errors to the admin API's
// shared error shapes.
func writeRegistryError(c *gin.Context, err error, what string) {
	switch {
	case errors.Is(err, registries.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
	case errors.Is(err, registries.ErrConflict):
		WriteError(c, http.StatusConflict, CodeConflict, "a registry with this slug already exists or was removed; slugs are never reused",
			FieldError{Field: "slug", Message: "already in use"})
	case errors.Is(err, registries.ErrRetentionExpired):
		WriteError(c, http.StatusConflict, CodeConflict, "the retention period for this registry has ended; it can no longer be restored")
	case errors.Is(err, registries.ErrState):
		WriteError(c, http.StatusConflict, CodeConflict, "registry is not in a state that allows this change")
	case errors.Is(err, registries.ErrInvalidSlug):
		validationFailure(c, "slug", strings.TrimPrefix(err.Error(), registries.ErrInvalidSlug.Error()+": "))
	case errors.Is(err, registries.ErrHostnameInUse):
		WriteError(c, http.StatusConflict, CodeConflict, "this hostname is already in use",
			FieldError{Field: "hostname", Message: "already in use"})
	case errors.Is(err, registries.ErrInvalidHostname):
		validationFailure(c, "hostname", strings.TrimPrefix(err.Error(), registries.ErrInvalidHostname.Error()+": "))
	case errors.Is(err, registries.ErrBaseDomainNotConfigured):
		validationFailure(c, "ecosystem", "needs hostname addressing, but this deployment has no registry base domain configured")
	case errors.Is(err, registries.ErrAddressingChange):
		validationFailure(c, "settings", "would change how the registry is addressed, which is immutable")
	case errors.Is(err, registries.ErrCredentialNotBound):
		validationFailure(c, "upstream_credential_id", "is not bound to this upstream_url")
	case errors.Is(err, registries.ErrInvalid):
		validationFailure(c, "body", strings.TrimPrefix(err.Error(), registries.ErrInvalid.Error()+": "))
	default:
		WriteInternalError(c, err, what)
	}
}

// invalidateRegistry drops cached request resolutions of r after a change.
func invalidateRegistry(deps Deps, r registries.Registry) {
	if deps.RegistryInvalidator != nil {
		deps.RegistryInvalidator.Invalidate(r)
	}
}

// recordRegistryAudit records action on r, with the registry's identity and
// extra in Metadata.
func recordRegistryAudit(c *gin.Context, deps Deps, action string, r registries.Registry, extra map[string]any) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = r.TenantID
	for k, v := range extra {
		event.Metadata[k] = v
	}
	event.Metadata["registry_id"] = r.ID
	event.Metadata["slug"] = r.Slug
	event.Metadata["ecosystem"] = string(r.Ecosystem)
	event.Metadata["kind"] = string(r.Kind)
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// checkUpstreamURL validates a mirror's upstream URL, writing a 422 and
// returning false when it is unusable or points at a private address.
func checkUpstreamURL(c *gin.Context, raw string) bool {
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		validationFailure(c, "upstream_url", "is required for a mirror")
	case len(raw) > maxRegistryUpstreamURLLen:
		validationFailure(c, "upstream_url", "is too long")
	case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "":
		validationFailure(c, "upstream_url", "must be an absolute http or https URL")
	case u.User != nil:
		validationFailure(c, "upstream_url", "must not contain credentials; use an upstream credential")
	case !IsSafeUpstreamURL(c.Request.Context(), PrincipalFrom(c).OrganizationID, raw):
		validationFailure(c, "upstream_url", "must be a public, resolvable host: not loopback, link-local, or a private address")
	default:
		return true
	}
	return false
}

// checkMirrorUpstream checks a mirror's upstream URL, raw already normalized
// for eco. An ecosystem pinned to one upstream takes exactly that one, a known
// public host the dial-time guard still covers; any other is held to
// checkUpstreamURL.
func checkMirrorUpstream(c *gin.Context, eco ecosystem.Ecosystem, raw string) bool {
	pinned, ok := registries.PinnedUpstream(eco)
	if !ok {
		return checkUpstreamURL(c, raw)
	}
	if !registries.UpstreamAllowed(eco, raw) {
		validationFailure(c, "upstream_url", "must be "+pinned+": "+string(eco)+" registries can only mirror it")
		return false
	}
	return true
}

// requireHubCredential refuses (422), where the deployment requires one, a
// Docker Hub mirror r that references no upstream credential, so no mirror is
// created, or pointed at Docker Hub or stripped of its credential, to draw on
// the anonymous limit every tenant shares. It returns false after writing the
// response.
func requireHubCredential(c *gin.Context, deps Deps, r registries.Registry) bool {
	if !deps.RequireDockerHubCredential || !r.AnonymousDockerHub() {
		return true
	}
	validationFailure(c, "upstream_credential_id", registries.DockerHubCredentialRequired)
	return false
}

// checkCredentialRef verifies the tenant owns the referenced upstream
// credential and returns it, writing a 422 and returning false if not.
func checkCredentialRef(c *gin.Context, deps Deps, tenantID, id string) (upstreamcred.Credential, bool) {
	if deps.UpstreamCredentials == nil {
		WriteInternalError(c, errors.New("upstream credential store not configured"), "check upstream credential")
		return upstreamcred.Credential{}, false
	}
	cred, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, id)
	switch {
	case err == nil:
		return cred, true
	case errors.Is(err, upstreamcred.ErrNotFound):
		validationFailure(c, "upstream_credential_id", "does not name an upstream credential of this tenant")
	default:
		WriteInternalError(c, err, "check upstream credential")
	}
	return upstreamcred.Credential{}, false
}

// checkCredentialBinding writes a 422 and returns false when upstreamURL is
// outside the credential's allowed_upstreams. field names what the caller
// changed: upstream_credential_id when attaching, else upstream_url.
func checkCredentialBinding(c *gin.Context, cred upstreamcred.Credential, upstreamURL, field string) bool {
	if upstreamcred.BoundTo(cred.AllowedUpstreams, upstreamURL) {
		return true
	}
	msg := "is not covered by the credential's allowed_upstreams"
	if len(cred.AllowedUpstreams) == 0 {
		msg = "names a credential that has no allowed_upstreams; bind it with its secret first"
	}
	validationFailure(c, field, msg)
	return false
}

// requireCredentialsWrite gates attaching, changing or clearing a mirror's
// upstream credential, or repointing a credentialed mirror, on the
// permission that manages the credentials themselves.
func requireCredentialsWrite(c *gin.Context) bool {
	if !HasPermission(PrincipalFrom(c), rbac.PermissionCredentialsWrite) {
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission: changing a mirror's upstream credential requires "+string(rbac.PermissionCredentialsWrite))
		return false
	}
	return true
}

func checkDisplayName(c *gin.Context, name string) bool {
	if name == "" || len(name) > maxRegistryDisplayNameLen {
		validationFailure(c, "display_name", "must be 1 to "+strconv.Itoa(maxRegistryDisplayNameLen)+" characters")
		return false
	}
	return true
}

func checkRetentionDays(c *gin.Context, days int) bool {
	if err := registries.ValidateRetentionDays(days); err != nil {
		validationFailure(c, "retention_days", "must be between "+strconv.Itoa(registries.MinRetentionDays)+" and "+strconv.Itoa(registries.MaxRetentionDays))
		return false
	}
	return true
}

// hostedEcosystemNames lists, for a validation message, the ecosystems a
// tenant can host.
func hostedEcosystemNames() string {
	var names []string
	for _, eco := range ecosystem.HostedCapable() {
		names = append(names, string(eco))
	}
	return strings.Join(names, ", ")
}

// createRegistryHandler creates a mirror or hosted registry.
//
// @Summary		Create a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. A mirror needs an
// @Description	`upstream_url` (checked against the private-network rules) and may reference an
// @Description	`upstream_credential_id`; a hosted registry has neither. A tenant holds a limited number of
// @Description	active mirrors and of active hosted registries (403 `quota_exceeded`); a license can raise
// @Description	either. The slug is immutable and never reused, even after the registry is removed. `retention_days` (1 to 3650, default 30) is how long it
// @Description	stays restorable after removal. `strict_mode` (hosted only, default true) is
// @Description	whether only names a reservation of the registry covers can be published.
// @Description	A docker, terraform or OCI helm registry is reached on a hostname: `<slug>.<registry
// @Description	base domain>` always, and `hostname` as well when given, which becomes the primary one.
// @Description	A 409 on `hostname` means another registry holds it; a registry holds a limited number of
// @Description	custom hostnames (403 `quota_exceeded`). A `hostname` outside the registry base domain is
// @Description	verified first: it needs a CNAME record to the platform hostname and the tenant's TXT record
// @Description	(`GET /api/v1/tenants/{tenant_id}/registry-hostnames/challenge`), and a 422 says which
// @Description	records to add. Kurra rechecks the CNAME periodically and releases it if it keeps failing. A
// @Description	deployment can turn verification off.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createRegistryRequest	true	"Registry"
// @Success		201	{object}	registries.Registry
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the tenant's mirror or hosted registry limit is reached"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug or hostname already used"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad slug, hostname, ecosystem, kind or upstream, a hostname whose DNS does not show it belongs to the registry, an unknown credential, or a Docker Hub mirror with no credential where the deployment requires one"
// @Failure		429	{object}	ErrorEnvelope	"rate_limited: hostnames were verified a moment ago; carries Retry-After"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		503	{object}	ErrorEnvelope	"internal_error: other mirror changes in the tenant held it too long; retry after the Retry-After delay"
// @Router			/api/v1/tenants/{tenant_id}/registries [post]
func createRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req createRegistryRequest
		if !BindJSON(c, &req) {
			return
		}
		req.Slug = strings.TrimSpace(req.Slug)
		req.Hostname = strings.TrimSpace(req.Hostname)
		req.DisplayName = strings.TrimSpace(req.DisplayName)
		kind := registries.Kind(req.Kind)

		// An unknown ecosystem parses to "", which AddressingFor reports as unknown.
		eco, _ := ecosystem.Parse(req.Ecosystem)
		addressing, ok := registries.AddressingFor(eco, req.Settings)
		if !ok {
			validationFailure(c, "ecosystem", "must be one of "+strings.Join(ecosystem.Names(), ", "))
			return
		}
		if kind != registries.KindMirror && kind != registries.KindHosted {
			validationFailure(c, "kind", "must be mirror or hosted")
			return
		}
		if !registries.KindAllowed(eco, kind) {
			validationFailure(c, "kind", "must be mirror: "+string(eco)+" registries can only be mirrors")
			return
		}
		var hostname string
		slugDerived := false
		if req.Hostname != "" {
			if addressing != registries.AddressingHostname {
				validationFailure(c, "hostname", hostnameOnlyMessage)
				return
			}
			if hostname, ok = checkHostnameSyntax(c, deps, req.Hostname); !ok {
				return
			}
			if req.Slug == "" {
				req.Slug, slugDerived = registries.SlugFromHostname(hostname), true
			}
		}
		if req.DisplayName == "" {
			req.DisplayName = req.Slug
		}
		if err := registries.ValidateSlugFor(addressing, req.Slug); err != nil {
			if slugDerived {
				validationFailure(c, "slug", "cannot be derived from this hostname ("+
					strings.TrimPrefix(err.Error(), registries.ErrInvalidSlug.Error()+": ")+"); send one")
				return
			}
			writeRegistryError(c, err, "create registry")
			return
		}
		if err := registries.ValidateEcosystemSlug(eco, req.Slug); err != nil {
			writeRegistryError(c, err, "create registry")
			return
		}
		if hostname != "" && !verifyHostname(c, deps, tenantID, hostname, platformHostname(deps, req.Slug)) {
			return
		}
		if !checkRegistrySettings(c, eco, kind, req.Settings) {
			return
		}
		if !checkDisplayName(c, req.DisplayName) {
			return
		}
		retentionDays := 0 // the store applies the default
		if req.RetentionDays != nil {
			if !checkRetentionDays(c, *req.RetentionDays) {
				return
			}
			retentionDays = *req.RetentionDays
		}
		limit := 0
		switch kind {
		case registries.KindMirror:
			req.UpstreamURL = registries.NormalizeUpstream(eco, req.UpstreamURL)
			if !requireHubCredential(c, deps, registries.Registry{Ecosystem: eco, Kind: kind, UpstreamURL: req.UpstreamURL, UpstreamCredentialID: req.UpstreamCredentialID}) {
				return
			}
			if !checkMirrorUpstream(c, eco, req.UpstreamURL) {
				return
			}
			if req.UpstreamCredentialID != "" && !requireCredentialsWrite(c) {
				return
			}
			if req.UpstreamCredentialID != "" {
				cred, ok := checkCredentialRef(c, deps, tenantID, req.UpstreamCredentialID)
				if !ok || !checkCredentialBinding(c, cred, req.UpstreamURL, "upstream_credential_id") {
					return
				}
			}
			if req.StrictMode != nil {
				validationFailure(c, "strict_mode", "applies to hosted registries only")
				return
			}
			var err error
			if limit, err = effectiveMaxMirrors(c.Request.Context(), deps, PrincipalFrom(c).OrganizationID); err != nil {
				WriteInternalError(c, err, "mirror limit")
				return
			}
		case registries.KindHosted:
			if req.UpstreamURL != "" || req.UpstreamCredentialID != "" {
				validationFailure(c, "kind", "hosted registries have no upstream: omit upstream_url and upstream_credential_id")
				return
			}
			var err error
			if limit, err = effectiveMaxHosted(c.Request.Context(), deps, PrincipalFrom(c).OrganizationID); err != nil {
				WriteInternalError(c, err, "hosted registry limit")
				return
			}
		}

		created, err := deps.Registries.CreateWithinLimit(c.Request.Context(), registries.Registry{
			TenantID: tenantID, Ecosystem: eco, Kind: kind, Slug: req.Slug,
			DisplayName: req.DisplayName, Settings: req.Settings, RetentionDays: retentionDays,
			UpstreamURL: req.UpstreamURL, UpstreamCredentialID: req.UpstreamCredentialID,
			StrictMode: req.StrictMode, CustomHostname: hostname,
		}, limit)
		if WriteLimitError(c, err) {
			return
		}
		if slugDerived && errors.Is(err, registries.ErrConflict) {
			WriteError(c, http.StatusConflict, CodeConflict,
				"a registry with the slug derived from this hostname already exists or was removed; send a slug of your own",
				FieldError{Field: "slug", Message: "already in use"})
			return
		}
		if err != nil {
			writeRegistryError(c, err, "create registry")
			return
		}
		invalidateRegistry(deps, created)
		createdMeta := map[string]any{
			"display_name":   created.DisplayName,
			"retention_days": created.RetentionDays,
		}
		if hostname != "" {
			createdMeta["hostname"] = hostname
		}
		if created.UpstreamURL != "" {
			createdMeta["upstream_url"] = created.UpstreamURL
		}
		if created.UpstreamCredentialID != "" {
			createdMeta["upstream_credential_id"] = created.UpstreamCredentialID
		}
		if created.StrictMode != nil {
			createdMeta["strict_mode"] = *created.StrictMode
		}
		if len(created.Settings) > 0 {
			createdMeta["settings"] = created.Settings
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryCreate, created, createdMeta)
		if req.StrictMode != nil {
			ch := audit.Changes{}
			ch.Set("strict_mode", nil, *req.StrictMode)
			recordRegistryAudit(c, deps, audit.ActionRegistryStrictMode, created, ch.Apply(nil))
		}
		auditDeliveryMode(c, deps, registries.Registry{}, created)
		if created.Ecosystem == ecosystem.Helm {
			auditHelmMirrorSettings(c, deps, registries.Registry{}, created)
		}
		auditAttestationPublishers(c, deps, registries.Registry{}, created)
		created.Environment = registryEnvironment(c.Request.Context(), deps, created.TenantID)
		one := []registries.Registry{created}
		if err := fillHostnames(c.Request.Context(), deps, tenantID, one); err != nil {
			WriteInternalError(c, err, "list registry hostnames")
			return
		}
		c.JSON(http.StatusCreated, one[0])
	}
}

// listRegistriesHandler lists a tenant's registries.
//
// @Summary		List registries
// @Description	Requires the `registries:read` permission on `tenant_id`. Lists active registries
// @Description	unless `state` says otherwise.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	false	"Only this ecosystem"
// @Param			kind		query	string	false	"Only this kind"	Enums(mirror, hosted)
// @Param			state		query	string	false	"Lifecycle state (default active)"	Enums(active, removed, purged)
// @Param			upstream_credential_id	query	string	false	"Only mirrors referencing this upstream credential"
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200)"
// @Success		200	{object}	object{data=[]registries.Registry,meta=paginationMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor or filter"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries [get]
func listRegistriesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		filter := registries.ListFilter{
			Kind:  registries.Kind(c.Query("kind")),
			State: registries.State(c.Query("state")), Cursor: c.Query("cursor"),
			UpstreamCredentialID: c.Query("upstream_credential_id"),
		}
		if filter.UpstreamCredentialID != "" {
			if _, err := uuid.Parse(filter.UpstreamCredentialID); err != nil {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "upstream_credential_id must be a credential id")
				return
			}
		}
		if raw := c.Query("ecosystem"); raw != "" {
			eco, ok := ecosystem.Parse(raw)
			if !ok {
				WriteError(c, http.StatusBadRequest, CodeBadRequest, "unknown ecosystem")
				return
			}
			filter.Ecosystem = eco
		}
		if filter.Kind != "" && filter.Kind != registries.KindMirror && filter.Kind != registries.KindHosted {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "kind must be mirror or hosted")
			return
		}
		switch filter.State {
		case "", registries.StateActive, registries.StateRemoved, registries.StatePurged:
		default:
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "state must be active, removed or purged")
			return
		}
		filter.Limit, _ = strconv.Atoi(c.Query("limit"))

		page, err := deps.Registries.List(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list registries")
			return
		}
		if err := fillHostnames(c.Request.Context(), deps, tenantID, page.Records); err != nil {
			WriteInternalError(c, err, "list registry hostnames")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"data": withEnvironment(c.Request.Context(), deps, tenantID, page.Records),
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// getRegistryHandler returns one registry, including a removed one.
//
// @Summary		Get a registry
// @Description	Requires the `registries:read` permission on `tenant_id`.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	registries.Registry
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id} [get]
func getRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		r, err := deps.Registries.GetAny(c.Request.Context(), tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "get registry")
			return
		}
		one := []registries.Registry{r}
		if err := fillHostnames(c.Request.Context(), deps, tenantID, one); err != nil {
			WriteInternalError(c, err, "list registry hostnames")
			return
		}
		one[0].Environment = registryEnvironment(c.Request.Context(), deps, tenantID)
		c.JSON(http.StatusOK, one[0])
	}
}

// updateRegistryHandler changes a registry's mutable fields.
//
// @Summary		Update a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Only the fields present
// @Description	change. `slug`, `ecosystem`, `kind` and `addressing` are immutable and a 422 if sent.
// @Description	A removed registry is a 404. `strict_mode` is for hosted registries only.
// @Description	`hostname` makes another host the primary hostname of a docker, terraform or OCI helm
// @Description	registry, adding it first when the registry does not hold it. Clients and lockfiles record
// @Description	the address, so the request is a 422 until `confirm_hostname_change` repeats the new
// @Description	hostname. The previous primary keeps serving; release it with
// @Description	`DELETE /api/v1/tenants/{tenant_id}/registry-hostnames/{hostname}`. `hostname` must be the
// @Description	only field of its request. A 409 means another registry holds the name; adding one past the
// @Description	registry's custom hostname limit is a 403 `quota_exceeded`.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			registry_id	path	string					true	"Registry ID"
// @Param			body		body	updateRegistryRequest	true	"Fields to change"
// @Success		200	{object}	registries.Registry
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: immutable field sent, no fields given, an invalid value, a hostname change without confirm_hostname_change, a hostname whose DNS does not show it belongs to the registry, or a change of upstream_url or upstream_credential_id that leaves a Docker Hub mirror with no credential where the deployment requires one"
// @Failure		429	{object}	ErrorEnvelope	"rate_limited: hostnames were verified a moment ago; carries Retry-After"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id} [patch]
func updateRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		LimitBody(c, DefaultJSONBodyLimit)
		raw, err := c.GetRawData() //nolint:forbidigo // bounded and time-limited by the LimitBody call above; the bytes are decoded twice
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			WriteError(c, http.StatusRequestEntityTooLarge, CodeBadRequest, ErrBodyTooLarge.Error())
			return
		}
		var present map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &present) != nil || present == nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		for _, f := range immutableRegistryFields {
			if _, sent := present[f]; sent {
				validationFailure(c, f, "cannot be changed after the registry is created")
				return
			}
		}
		var req updateRegistryRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		if req.Hostname != nil || req.ConfirmHostnameChange != "" {
			switch {
			case req.Hostname == nil:
				validationFailure(c, "confirm_hostname_change", "confirms a hostname change: send hostname too")
			case req.DisplayName != nil || req.Settings != nil || req.UpstreamURL != nil ||
				req.UpstreamCredentialID != nil || req.RetentionDays != nil || req.StrictMode != nil:
				validationFailure(c, "hostname", "must be changed on its own: send the other fields in a separate request")
			default:
				updateRegistryHostname(c, deps, tenantID, c.Param("registry_id"), req)
			}
			return
		}
		if req.RetentionDays != nil && !checkRetentionDays(c, *req.RetentionDays) {
			return
		}
		if req.DisplayName == nil && req.Settings == nil && req.UpstreamURL == nil &&
			req.UpstreamCredentialID == nil && req.RetentionDays == nil && req.StrictMode == nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "no fields to update",
				FieldError{Field: "body", Message: "must contain at least one field to change"})
			return
		}

		ctx := c.Request.Context()
		current, err := deps.Registries.Get(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "update registry")
			return
		}
		if req.Settings != nil && !checkRegistrySettings(c, current.Ecosystem, current.Kind, req.Settings) {
			return
		}
		if req.Settings != nil && current.Ecosystem == ecosystem.Helm {
			wasOCI, _ := current.Settings[registries.SettingHelmOCI].(bool)
			if isOCI, _ := req.Settings[registries.SettingHelmOCI].(bool); isOCI != wasOCI {
				validationFailure(c, "settings."+registries.SettingHelmOCI, "cannot be changed after the registry is created")
				return
			}
		}
		u := registries.Update{
			Settings: req.Settings, UpstreamURL: req.UpstreamURL, UpstreamCredentialID: req.UpstreamCredentialID,
			RetentionDays: req.RetentionDays, StrictMode: req.StrictMode,
		}
		if req.StrictMode != nil {
			if current.Kind != registries.KindHosted {
				validationFailure(c, "strict_mode", "applies to hosted registries only")
				return
			}
		}
		if req.DisplayName != nil {
			name := strings.TrimSpace(*req.DisplayName)
			if !checkDisplayName(c, name) {
				return
			}
			u.DisplayName = &name
		}
		if current.Kind == registries.KindHosted && (req.UpstreamURL != nil || req.UpstreamCredentialID != nil) {
			validationFailure(c, "upstream_url", "hosted registries have no upstream")
			return
		}
		if req.UpstreamURL != nil {
			normalized := registries.NormalizeUpstream(current.Ecosystem, *req.UpstreamURL)
			req.UpstreamURL = &normalized
		}
		effCredID, effURL := current.UpstreamCredentialID, current.UpstreamURL
		if req.UpstreamCredentialID != nil {
			effCredID = *req.UpstreamCredentialID
		}
		if req.UpstreamURL != nil {
			effURL = *req.UpstreamURL
		}
		// Only a change of the upstream or its credential is held to the
		// requirement: an anonymous Docker Hub mirror that exists can still be
		// renamed or have its settings changed.
		if req.UpstreamURL != nil || req.UpstreamCredentialID != nil {
			saved := current
			saved.UpstreamURL, saved.UpstreamCredentialID = effURL, effCredID
			if !requireHubCredential(c, deps, saved) {
				return
			}
		}
		if req.UpstreamURL != nil && !checkMirrorUpstream(c, current.Ecosystem, *req.UpstreamURL) {
			return
		}
		if req.UpstreamURL != nil && !upstreamChangeAllowed(c, deps, current, *req.UpstreamURL) {
			return
		}
		if (req.UpstreamCredentialID != nil ||
			(req.UpstreamURL != nil && *req.UpstreamURL != current.UpstreamURL && current.UpstreamCredentialID != "")) &&
			!requireCredentialsWrite(c) {
			return
		}
		// The credential that will be attached after this change must be
		// bound to the upstream it will be sent to; a PATCH that only
		// detaches skips the check.
		if effCredID != "" && (req.UpstreamURL != nil || req.UpstreamCredentialID != nil) {
			cred, ok := checkCredentialRef(c, deps, tenantID, effCredID)
			if !ok {
				return
			}
			field := "upstream_url"
			if req.UpstreamCredentialID != nil {
				field = "upstream_credential_id"
			}
			if !checkCredentialBinding(c, cred, effURL, field) {
				recordRegistryAudit(c, deps, audit.ActionRegistryUpdate, current, map[string]any{"refused": "credential_not_bound"})
				return
			}
		}

		if !resetMirrorHistory(c, deps, current, req) {
			return
		}

		updated, err := deps.Registries.Update(ctx, tenantID, current.ID, u)
		if err != nil {
			writeRegistryError(c, err, "update registry")
			return
		}
		invalidateRegistry(deps, updated)
		if mirrorUpstreamChanges(current, req) {
			invalidateRegistryUpstream(deps, updated.TenantID, updated.ID)
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryUpdate, updated,
			registryChanges(current, updated).Apply(map[string]any{"fields": changedFields(req)}))
		if req.StrictMode != nil {
			ch := audit.Changes{}
			ch.Set("strict_mode", boolPtrValue(current.StrictMode), boolPtrValue(updated.StrictMode))
			recordRegistryAudit(c, deps, audit.ActionRegistryStrictMode, updated, ch.Apply(nil))
		}
		auditDeliveryMode(c, deps, current, updated)
		if updated.Ecosystem == ecosystem.Helm {
			auditHelmMirrorSettings(c, deps, current, updated)
		}
		auditAttestationPublishers(c, deps, current, updated)
		updated.Environment = registryEnvironment(c.Request.Context(), deps, updated.TenantID)
		c.JSON(http.StatusOK, updated)
	}
}

// resetMirrorHistory tells Deps.MirrorUpstreamChanged that a mirror is about
// to be pointed at a different upstream, or given a different credential
// (which can reveal a different feed at the same URL), so what was learned
// about versions from the old one is not carried over. It runs before the
// registry is updated: a failure leaves the registry unchanged. It returns
// false after writing the response.
func resetMirrorHistory(c *gin.Context, deps Deps, current registries.Registry, req updateRegistryRequest) bool {
	if deps.MirrorUpstreamChanged == nil || !mirrorUpstreamChanges(current, req) {
		return true
	}
	if err := deps.MirrorUpstreamChanged(c.Request.Context(), current); err != nil {
		WriteInternalError(c, err, "reset mirror release history")
		return false
	}
	return true
}

// mirrorUpstreamChanges reports whether req points a mirror at a different
// upstream URL or gives it a different credential.
func mirrorUpstreamChanges(current registries.Registry, req updateRegistryRequest) bool {
	if current.Kind != registries.KindMirror {
		return false
	}
	urlChanged := req.UpstreamURL != nil &&
		strings.TrimRight(*req.UpstreamURL, "/") != strings.TrimRight(current.UpstreamURL, "/")
	credentialChanged := req.UpstreamCredentialID != nil && *req.UpstreamCredentialID != current.UpstreamCredentialID
	return urlChanged || credentialChanged
}

// MirrorCache is what the registry routes need to know about a mirror's
// cached content, satisfied by the catalog store.
type MirrorCache interface {
	catalog.PrefixChecker
	catalog.PrefixForgetter
}

// upstreamChangeAllowed refuses, with a 409, to point a mirror at a different
// upstream while it holds cached content: every later pull would be served
// from the cache without asking the new upstream, so bytes fetched from one
// upstream would pass for another's. Purge the cache first. It returns false
// after writing the response.
func upstreamChangeAllowed(c *gin.Context, deps Deps, current registries.Registry, newURL string) bool {
	if current.Kind != registries.KindMirror ||
		strings.TrimRight(newURL, "/") == strings.TrimRight(current.UpstreamURL, "/") {
		return true
	}
	ctx := c.Request.Context()
	hasContent := true
	if deps.MirrorCache != nil {
		var err error
		hasContent, err = deps.MirrorCache.HasPrefix(ctx, current.TenantID, registries.StoragePrefix(current.ID))
		if err != nil {
			WriteInternalError(c, err, "registry cache lookup")
			return false
		}
	}
	if !hasContent {
		return true
	}
	recordRegistryAudit(c, deps, audit.ActionRegistryUpdate, current, map[string]any{
		"refused":                "upstream_url_with_cached_content",
		"upstream_url":           current.UpstreamURL,
		"requested_upstream_url": newURL,
	})
	WriteError(c, http.StatusConflict, CodeConflict,
		"this mirror has cached content from its current upstream; purge its cache (POST .../cache/purge) before changing the upstream URL")
	return false
}

// purgeRegistryCacheHandler deletes an active mirror's cached content.
//
// @Summary		Purge a mirror's cached content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: deletes every
// @Description	object the mirror cached and forgets its catalog entries; the registry stays as it is and
// @Description	refills from its upstream on the next pull. Needed before a mirror's `upstream_url` can
// @Description	change. Mirrors only (a hosted registry's content is what was published, a 422). Fails with
// @Description	501 when the tenant's storage backend cannot delete by prefix.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	object{deleted_objects=int}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: not a mirror"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented: storage cannot delete by prefix"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/cache/purge [post]
func purgeRegistryCacheHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		current, err := deps.Registries.Get(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "purge registry cache")
			return
		}
		if current.Kind != registries.KindMirror {
			validationFailure(c, "registry_id", "only a mirror has a cache to purge")
			return
		}
		if deps.MirrorCache == nil {
			WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "this deployment cannot purge a mirror's cache")
			return
		}

		purger := registries.Purger{Content: deps.RegistryContent}
		deleted, err := purger.PurgeCache(ctx, current)
		if errors.Is(err, registries.ErrContentUnsupported) {
			WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "this deployment's storage cannot delete a registry's content by prefix")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "purge registry cache")
			return
		}
		if _, err := deps.MirrorCache.ForgetPrefix(ctx, tenantID, registries.StoragePrefix(current.ID)); err != nil {
			WriteInternalError(c, err, "forget registry cache")
			return
		}
		if deps.RegistryInvalidator != nil {
			deps.RegistryInvalidator.Invalidate(current)
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryCachePurge, current, map[string]any{"deleted_objects": deleted})
		c.JSON(http.StatusOK, gin.H{"deleted_objects": deleted})
	}
}

// auditHelmMirrorSettings records a change to the settings of a classic Helm
// mirror that widen what it lists or fetches: merge_pruned_versions and
// chart_hosts. before is the zero Registry for a new registry, whose values
// are recorded when they differ from the defaults.
func auditHelmMirrorSettings(c *gin.Context, deps Deps, before, after registries.Registry) {
	if after.Kind != registries.KindMirror {
		return
	}
	if on, was := registries.HelmMergePrunedVersions(after.Settings), registries.HelmMergePrunedVersions(before.Settings); on != was {
		ch := audit.Changes{}
		ch.Set("merge_pruned_versions", was, on)
		recordRegistryAudit(c, deps, audit.ActionRegistryMergePruned, after, ch.Apply(nil))
	}
	if hosts, was := registries.HelmChartHosts(after.Settings), registries.HelmChartHosts(before.Settings); !slices.Equal(hosts, was) {
		ch := audit.Changes{}
		ch.Set("chart_hosts", nonNilStrings(was), nonNilStrings(hosts))
		recordRegistryAudit(c, deps, audit.ActionRegistryChartHosts, after, ch.Apply(nil))
	}
}

// auditAttestationPublishers records a change to the signers a hosted registry
// accepts attestations from, with the list it replaced: widening or clearing it
// loosens what the registry vouches for. before is the zero Registry for a new
// registry, whose list is recorded when it is not empty.
func auditAttestationPublishers(c *gin.Context, deps Deps, before, after registries.Registry) {
	if after.Kind != registries.KindHosted {
		return
	}
	now, was := registries.AttestationPublishers(after.Settings), registries.AttestationPublishers(before.Settings)
	if slices.Equal(now, was) {
		return
	}
	ch := audit.Changes{}
	ch.Set("attestation_publishers", nonNilStrings(was), nonNilStrings(now))
	recordRegistryAudit(c, deps, audit.ActionRegistryAttestationPublishers, after, ch.Apply(nil))
}

// registryChanges is what an update changed on a registry, settings by key.
func registryChanges(before, after registries.Registry) audit.Changes {
	ch := audit.Changes{}
	ch.Set("display_name", before.DisplayName, after.DisplayName)
	ch.Set("upstream_url", before.UpstreamURL, after.UpstreamURL)
	ch.Set("upstream_credential_id", before.UpstreamCredentialID, after.UpstreamCredentialID)
	ch.Set("retention_days", before.RetentionDays, after.RetentionDays)
	ch.Set("strict_mode", boolPtrValue(before.StrictMode), boolPtrValue(after.StrictMode))
	settingsChanges(ch, "settings.", before.Settings, after.Settings)
	return ch
}

// settingsChanges adds each key whose value differs between before and
// after to ch, named prefix+key; an absent key is a null.
func settingsChanges(ch audit.Changes, prefix string, before, after map[string]any) {
	for k, v := range after {
		ch.Set(prefix+k, before[k], v)
	}
	for k, v := range before {
		if _, kept := after[k]; !kept {
			ch.Set(prefix+k, v, nil)
		}
	}
}

// boolPtrValue is *p, or nil for a nil p, for an audit value.
func boolPtrValue(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

// nonNilStrings is s, or an empty list for nil, so an audit value is a JSON
// list either way.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// changedFields lists which fields an update sent.
func changedFields(req updateRegistryRequest) []string {
	fields := []string{}
	if req.DisplayName != nil {
		fields = append(fields, "display_name")
	}
	if req.Settings != nil {
		fields = append(fields, "settings")
	}
	if req.UpstreamURL != nil {
		fields = append(fields, "upstream_url")
	}
	if req.UpstreamCredentialID != nil {
		fields = append(fields, "upstream_credential_id")
	}
	if req.RetentionDays != nil {
		fields = append(fields, "retention_days")
	}
	if req.StrictMode != nil {
		fields = append(fields, "strict_mode")
	}
	return fields
}

// deleteRegistryHandler soft-deletes a registry.
//
// @Summary		Remove a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Soft delete: the registry
// @Description	stops serving at once but the row is kept, so its slug is never reused.
// @Description	Removing an already removed registry is a no-op.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id} [delete]
func deleteRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		removed, err := deps.Registries.Remove(c.Request.Context(), tenantID, c.Param("registry_id"))
		switch {
		case errors.Is(err, registries.ErrState):
			// Already removed: DELETE is idempotent, and nothing changed to audit.
			c.AbortWithStatus(http.StatusNoContent)
			return
		case err != nil:
			writeRegistryError(c, err, "remove registry")
			return
		}
		invalidateRegistry(deps, removed)
		recordRegistryAudit(c, deps, audit.ActionRegistryDelete, removed, nil)
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// restoreRegistryHandler brings a removed registry back.
//
// @Summary		Restore a removed registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Only a removed registry
// @Description	within its retention period can be restored; an active one is a 409, and so is one
// @Description	whose retention has ended or that was purged.
// @Description	Restoring counts against the tenant's mirror limit or, for a hosted registry, its hosted
// @Description	registry limit (403 quota_exceeded); the state and retention checks come first, so a
// @Description	registry past its retention is a 409 even when the tenant is full.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	registries.Registry
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the tenant's mirror or hosted registry limit is reached"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: not removed, retention ended, or purged"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		503	{object}	ErrorEnvelope	"internal_error: other mirror changes in the tenant held it too long; retry after the Retry-After delay"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/restore [post]
func restoreRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		current, err := deps.Registries.GetAny(c.Request.Context(), tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "restore registry")
			return
		}
		var limit int
		if current.Kind == registries.KindMirror {
			if limit, err = effectiveMaxMirrors(c.Request.Context(), deps, PrincipalFrom(c).OrganizationID); err != nil {
				WriteInternalError(c, err, "mirror limit")
				return
			}
		} else if limit, err = effectiveMaxHosted(c.Request.Context(), deps, PrincipalFrom(c).OrganizationID); err != nil {
			WriteInternalError(c, err, "hosted registry limit")
			return
		}
		restored, err := deps.Registries.RestoreWithinLimit(c.Request.Context(), tenantID, c.Param("registry_id"), time.Now(), limit)
		if WriteLimitError(c, err) {
			return
		}
		if err != nil {
			writeRegistryError(c, err, "restore registry")
			return
		}
		invalidateRegistry(deps, restored)
		recordRegistryAudit(c, deps, audit.ActionRegistryRestore, restored, nil)
		restored.Environment = registryEnvironment(c.Request.Context(), deps, restored.TenantID)
		c.JSON(http.StatusOK, restored)
	}
}

// purgeRegistryHandler permanently deletes a removed registry's content.
//
// @Summary		Purge a removed registry's content
// @Description	Requires the `registries:hard_delete` permission on `tenant_id`. Irreversible: deletes
// @Description	every object under the registry's storage prefix and marks it purged. The registry
// @Description	must be removed first (an active one is a 409). Purging an already purged registry
// @Description	repeats the content delete, so a purge that failed part-way can be retried. Fails
// @Description	with 501 when the tenant's storage backend cannot delete by prefix.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			registry_id	path	string	true	"Registry ID"
// @Success		200	{object}	registries.Registry
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the registry is still active"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Failure		501	{object}	ErrorEnvelope	"not_implemented: storage cannot delete by prefix"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/purge [post]
func purgeRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		current, err := deps.Registries.GetAny(ctx, tenantID, c.Param("registry_id"))
		if err != nil {
			writeRegistryError(c, err, "purge registry")
			return
		}
		if current.State == registries.StateActive {
			WriteError(c, http.StatusConflict, CodeConflict, "registry is still active; remove it before purging its content")
			return
		}

		purger := registries.Purger{
			Store:       deps.Registries,
			Content:     deps.RegistryContent,
			Invalidator: deps.RegistryInvalidator,
			Hooks:       deps.RegistryPurgeHooks,
		}
		purged, deleted, err := purger.Purge(ctx, current)
		if errors.Is(err, registries.ErrContentUnsupported) {
			WriteError(c, http.StatusNotImplemented, CodeNotImplemented, "this deployment's storage cannot delete a registry's content by prefix")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "purge registry")
			return
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryPurge, purged, map[string]any{"deleted_objects": deleted})
		c.JSON(http.StatusOK, purged)
	}
}
