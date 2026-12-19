package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	hostnameVerifyCNAME = "cname"
	hostnameVerifyOff   = "off"
)

func registryBaseDomain(deps Deps) registries.BaseDomain {
	d, _ := registries.ParseBaseDomain(deps.RegistryBaseDomain)
	return d
}

// ownHost is the host of this server's public base URL, which no registry
// may take: the console and API live there.
func ownHost(deps Deps) string {
	u, err := url.Parse(deps.BaseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

const hostnameOnlyMessage = "applies to docker, terraform and OCI helm registries only"

// checkHostnameSyntax normalises raw and writes a 422 naming the problem when
// it cannot be a registry hostname.
func checkHostnameSyntax(c *gin.Context, deps Deps, raw string) (string, bool) {
	host, err := registries.ValidateCustomHostname(raw, registryBaseDomain(deps))
	switch {
	case err == nil:
	case errors.Is(err, registries.ErrBaseDomainNotConfigured):
		validationFailure(c, "hostname", "needs a registry base domain, but this deployment has none configured")
		return "", false
	default:
		validationFailure(c, "hostname", strings.TrimPrefix(err.Error(), registries.ErrInvalidHostname.Error()+": "))
		return "", false
	}
	if own := ownHost(deps); own != "" && host == own {
		validationFailure(c, "hostname", "is this server's own address")
		return "", false
	}
	return host, true
}

// platformHostname is the registry's <slug>.<base domain> name, which a
// custom hostname has to point at.
func platformHostname(deps Deps, slug string) string {
	host, err := registryBaseDomain(deps).Hostname(slug)
	if err != nil {
		return ""
	}
	return host
}

// verifyHostname decides whether tenantID may claim host for a registry whose
// platform hostname is platform. A name under the base domain needs no proof;
// any other name needs the proof the deployment asks for: with "cname" a CNAME
// to the platform hostname and a TXT record with the tenant's token, which are
// checked now.
func verifyHostname(c *gin.Context, deps Deps, tenantID, host, platform string) bool {
	if registryBaseDomain(deps).Contains(host) || deps.RegistryHostnameVerify == hostnameVerifyOff {
		return true
	}
	if deps.RegistryHostnameVerifier == nil {
		validationFailure(c, "hostname", "cannot be verified on this server; use a name under "+string(registryBaseDomain(deps)))
		return false
	}
	if deps.RegistryHostnames == nil {
		WriteInternalError(c, errors.New("registry hostname store not configured"), "verify registry hostname")
		return false
	}
	token, err := deps.RegistryHostnames.HostnameChallenge(c.Request.Context(), tenantID)
	if err != nil {
		writeRegistryError(c, err, "read hostname challenge")
		return false
	}
	err = deps.RegistryHostnameVerifier.VerifyClaim(c.Request.Context(), registries.HostnameClaim{
		TenantID: tenantID, Hostname: host, Target: platform, Token: token,
	})
	var limited *registries.RateLimitedError
	switch {
	case err == nil:
		return true
	case errors.As(err, &limited):
		c.Header("Retry-After", strconv.Itoa(int(limited.Wait.Seconds())+1))
		WriteError(c, http.StatusTooManyRequests, CodeRateLimited, "hostnames were verified a moment ago; try again shortly")
	case errors.Is(err, registries.ErrHostnameUnverified):
		validationFailure(c, "hostname", "is not verified: "+err.Error())
	default:
		WriteInternalError(c, err, "verify registry hostname")
	}
	return false
}

// fillHostnames sets Hostnames on every hostname-addressed registry in regs,
// all of one tenant.
func fillHostnames(ctx context.Context, deps Deps, tenantID string, regs []registries.Registry) error {
	var ids []string
	for _, r := range regs {
		if r.Addressing == registries.AddressingHostname {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 || deps.RegistryHostnames == nil {
		return nil
	}
	byID, err := deps.RegistryHostnames.ListHostnamesFor(ctx, tenantID, ids)
	if err != nil {
		return err
	}
	for i := range regs {
		regs[i].Hostnames = byID[regs[i].ID]
	}
	return nil
}

// hostnameChangeWarning is the 422 an edit of the primary hostname gets until
// it is confirmed.
func hostnameChangeWarning(from, to string) string {
	return fmt.Sprintf("changing the hostname from %s to %s changes the address Kurra tells clients to use. "+
		"Lockfiles and configuration that recorded %s (image references, oci:// chart dependencies, "+
		".terraform.lock.hcl, module and provider sources, docker login and terraform login credentials) "+
		"keep working while it is served, which it is until you release it. "+
		"Send confirm_hostname_change set to %s to proceed", from, to, from, to)
}

// updateRegistryHostname changes the primary hostname of a registry. It is a
// change of its own: the other fields of the registry are not touched in the
// same request, so a refusal cannot leave half of it applied.
func updateRegistryHostname(c *gin.Context, deps Deps, tenantID, registryID string, req updateRegistryRequest) {
	ctx := c.Request.Context()
	if deps.RegistryHostnames == nil {
		WriteInternalError(c, errors.New("registry hostname store not configured"), "update registry hostname")
		return
	}
	current, err := deps.Registries.Get(ctx, tenantID, registryID)
	if err != nil {
		writeRegistryError(c, err, "update registry")
		return
	}
	if current.Addressing != registries.AddressingHostname {
		validationFailure(c, "hostname", hostnameOnlyMessage)
		return
	}

	host := registries.NormalizeHostname(*req.Hostname)
	if host == current.Hostname {
		respondRegistryWithHostnames(c, deps, current)
		return
	}
	hosts, err := deps.RegistryHostnames.ListHostnames(ctx, tenantID, registryID)
	if err != nil {
		writeRegistryError(c, err, "list registry hostnames")
		return
	}
	held := false
	for _, h := range hosts {
		held = held || h.Hostname == host
	}
	if !held {
		var ok bool
		if host, ok = checkHostnameSyntax(c, deps, host); !ok {
			return
		}
	}
	if registries.NormalizeHostname(req.ConfirmHostnameChange) != host {
		validationFailure(c, "confirm_hostname_change", hostnameChangeWarning(current.Hostname, host))
		return
	}

	// A held host is switched to without a DNS check, but the list above may
	// be stale: if the store no longer holds it, it is claimed like a new name.
	var updated registries.Registry
	switched := false
	if held {
		updated, err = deps.RegistryHostnames.SwitchPrimaryHostname(ctx, tenantID, registryID, host)
		switched = !errors.Is(err, registries.ErrHostnameNotHeld)
	}
	if !switched {
		if held {
			var ok bool
			if host, ok = checkHostnameSyntax(c, deps, host); !ok {
				return
			}
		}
		if !verifyHostname(c, deps, tenantID, host, platformHostname(deps, current.Slug)) {
			return
		}
		limit, err := effectiveMaxRegistryHostnames(ctx, deps, PrincipalFrom(c).OrganizationID)
		if err != nil {
			WriteInternalError(c, err, "registry hostname limit")
			return
		}
		updated, err = deps.RegistryHostnames.SetPrimaryHostname(ctx, tenantID, registryID, host, limit)
		if finishHostnameSet(c, err) {
			return
		}
	} else if finishHostnameSet(c, err) {
		return
	}
	invalidateRegistry(deps, current)
	invalidateRegistry(deps, updated)
	ch := audit.Changes{}
	ch.Set("hostname", current.Hostname, host)
	recordRegistryAudit(c, deps, audit.ActionRegistryHostnameChange, updated, ch.Apply(nil))
	respondRegistryWithHostnames(c, deps, updated)
}

// finishHostnameSet writes the response for a failed primary-hostname change
// and reports whether it did.
func finishHostnameSet(c *gin.Context, err error) bool {
	if WriteLimitError(c, err) {
		return true
	}
	if err != nil {
		writeRegistryError(c, err, "set registry hostname")
		return true
	}
	return false
}

func respondRegistryWithHostnames(c *gin.Context, deps Deps, r registries.Registry) {
	if r.Addressing == registries.AddressingHostname && deps.RegistryHostnames != nil {
		hosts, err := deps.RegistryHostnames.ListHostnames(c.Request.Context(), r.TenantID, r.ID)
		if err != nil {
			WriteInternalError(c, err, "list registry hostnames")
			return
		}
		r.Hostnames = hosts
	}
	r.Environment = registryEnvironment(c.Request.Context(), deps, r.TenantID)
	c.JSON(http.StatusOK, r)
}

// hostnameChallengeResponse is the TXT record a tenant adds for each custom
// hostname it claims.
type hostnameChallengeResponse struct {
	// RecordLabel goes in front of the hostname to make the record's name:
	// "_kurra-challenge" for "docker.example.com" is
	// "_kurra-challenge.docker.example.com".
	RecordLabel string `json:"record_label"`
	// RecordValue is the record's content. It is the tenant's own, the same
	// for every hostname, and never changes.
	RecordValue string `json:"record_value"`
} //@name HostnameChallenge

// getHostnameChallengeHandler returns a tenant's hostname challenge.
//
// @Summary		Get the tenant's hostname challenge
// @Description	Requires the `registries:read` permission on `tenant_id`. Returns the TXT record that shows a custom
// @Description	hostname outside the registry base domain is claimed by this tenant. Its value is the same for every
// @Description	hostname and never changes, so the record can be created before the registry is.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	hostnameChallengeResponse
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registry-hostnames/challenge [get]
func getHostnameChallengeHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		if deps.RegistryHostnames == nil {
			WriteInternalError(c, errors.New("registry hostname store not configured"), "read hostname challenge")
			return
		}
		token, err := deps.RegistryHostnames.HostnameChallenge(c.Request.Context(), tenantID)
		if err != nil {
			writeRegistryError(c, err, "read hostname challenge")
			return
		}
		c.JSON(http.StatusOK, hostnameChallengeResponse{
			RecordLabel: registries.HostnameChallengeLabel,
			RecordValue: registries.HostnameChallengeRecord(token),
		})
	}
}

// releaseRegistryHostnameHandler releases a custom hostname of a registry.
//
// @Summary		Release a registry hostname
// @Description	Requires the `registries:admin` permission on `tenant_id`. Stops a custom hostname of
// @Description	one of the tenant's registries serving, and frees its place against the registry's
// @Description	hostname limit. Clients still using it will fail to connect, pull, push or log in, so
// @Description	`confirm` must repeat the hostname or the request is a 422. The registry's primary
// @Description	hostname and its platform hostname (`<slug>.<registry base domain>`) cannot be released
// @Description	(409): make another hostname the primary first. A released hostname outside the registry
// @Description	base domain can be claimed by anyone who passes verification; one under it stays
// @Description	reserved to the tenant.
// @Tags			registries
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			hostname	path	string	true	"The hostname to release"
// @Param			confirm		query	string	true	"The hostname again, to confirm"
// @Success		204
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: the tenant holds no such custom hostname"
// @Failure		409	{object}	ErrorEnvelope	"conflict: the primary or platform hostname"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: confirm missing or not the hostname"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registry-hostnames/{hostname} [delete]
func releaseRegistryHostnameHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		host := registries.NormalizeHostname(c.Param("hostname"))
		if registries.NormalizeHostname(c.Query("confirm")) != host || host == "" {
			validationFailure(c, "confirm", fmt.Sprintf(
				"releasing %s stops it serving: clients still using it will fail to connect, pull, push or log in. "+
					"Send confirm=%s to proceed", host, host))
			return
		}
		if deps.RegistryHostnames == nil {
			WriteInternalError(c, errors.New("registry hostname store not configured"), "release registry hostname")
			return
		}
		reg, err := deps.RegistryHostnames.ReleaseHostname(c.Request.Context(), tenantID, host)
		switch {
		case errors.Is(err, registries.ErrNotFound):
			WriteError(c, http.StatusNotFound, CodeNotFound, "hostname not found")
			return
		case errors.Is(err, registries.ErrHostnamePrimary):
			WriteError(c, http.StatusConflict, CodeConflict, "this is the registry's primary hostname: make another hostname the primary first",
				FieldError{Field: "hostname", Message: "is the primary hostname"})
			return
		case errors.Is(err, registries.ErrHostnamePlatform):
			WriteError(c, http.StatusConflict, CodeConflict, "a platform hostname stays for the life of the registry",
				FieldError{Field: "hostname", Message: "is the platform hostname"})
			return
		case err != nil:
			WriteInternalError(c, err, "release registry hostname")
			return
		}
		invalidateRegistry(deps, reg)
		recordRegistryAudit(c, deps, audit.ActionRegistryHostnameRelease, reg, map[string]any{"hostname": host, "reason": "requested"})
		slog.InfoContext(c.Request.Context(), "registry hostname released", "registry_id", reg.ID, "hostname", host)
		c.Status(http.StatusNoContent)
	}
}
