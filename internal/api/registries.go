package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const (
	maxRegistryDisplayNameLen = 100
	maxRegistryUpstreamURLLen = 2048
)

// immutableRegistryFields are rejected on update: lockfiles record a
// registry's URL, so what forms it can never change.
var immutableRegistryFields = []string{"slug", "ecosystem", "kind", "addressing", "hostname"}

type createRegistryRequest struct {
	Ecosystem   string `json:"ecosystem"`
	Kind        string `json:"kind"` // "mirror" | "hosted"
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"` // defaults to the slug
	// Settings is kind- and ecosystem-specific.
	Settings map[string]any `json:"settings"`
	// UpstreamURL is required for a mirror and not allowed for a hosted registry.
	UpstreamURL string `json:"upstream_url"`
	// UpstreamCredentialID names an upstream credential of this tenant.
	UpstreamCredentialID string `json:"upstream_credential_id"`
} //@name CreateRegistryRequest

// updateRegistryRequest changes only the fields present. Slug, ecosystem,
// kind and addressing are immutable; sending any of them is a 422.
type updateRegistryRequest struct {
	DisplayName *string `json:"display_name"`
	// Settings replaces the settings object.
	Settings map[string]any `json:"settings"`
	// UpstreamURL changes a mirror's upstream.
	UpstreamURL *string `json:"upstream_url"`
	// UpstreamCredentialID changes the credential reference; an empty
	// string detaches it.
	UpstreamCredentialID *string `json:"upstream_credential_id"`
} //@name UpdateRegistryRequest

func validationFailure(c *gin.Context, field, message string) {
	WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, field+" "+message,
		FieldError{Field: field, Message: message})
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
	case errors.Is(err, registries.ErrState):
		WriteError(c, http.StatusConflict, CodeConflict, "registry is not in a state that allows this change")
	case errors.Is(err, registries.ErrInvalidSlug):
		validationFailure(c, "slug", strings.TrimPrefix(err.Error(), registries.ErrInvalidSlug.Error()+": "))
	case errors.Is(err, registries.ErrBaseDomainNotConfigured):
		validationFailure(c, "ecosystem", "needs hostname addressing, but this deployment has no registry base domain configured")
	case errors.Is(err, registries.ErrAddressingChange):
		validationFailure(c, "settings", "would change how the registry is addressed, which is immutable")
	case errors.Is(err, registries.ErrInvalid):
		validationFailure(c, "body", strings.TrimPrefix(err.Error(), registries.ErrInvalid.Error()+": "))
	default:
		WriteInternalError(c, err, what)
	}
}

func recordRegistryAudit(c *gin.Context, deps Deps, action string, r registries.Registry, extra string) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = r.TenantID
	event.Detail = "registry_id=" + r.ID + " slug=" + strconv.Quote(r.Slug) + " ecosystem=" + r.Ecosystem + " kind=" + string(r.Kind) + extra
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

// checkCredentialRef verifies the tenant owns the referenced upstream
// credential, writing a 422 and returning false if not.
func checkCredentialRef(c *gin.Context, deps Deps, tenantID, id string) bool {
	if deps.UpstreamCredentials == nil {
		WriteInternalError(c, errors.New("upstream credential store not configured"), "check upstream credential")
		return false
	}
	_, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, id)
	switch {
	case err == nil:
		return true
	case errors.Is(err, upstreamcred.ErrNotFound):
		validationFailure(c, "upstream_credential_id", "does not name an upstream credential of this tenant")
	default:
		WriteInternalError(c, err, "check upstream credential")
	}
	return false
}

func checkDisplayName(c *gin.Context, name string) bool {
	if name == "" || len(name) > maxRegistryDisplayNameLen {
		validationFailure(c, "display_name", "must be 1 to "+strconv.Itoa(maxRegistryDisplayNameLen)+" characters")
		return false
	}
	return true
}

// createRegistryHandler creates a mirror or hosted registry.
//
// @Summary		Create a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. A mirror needs an
// @Description	`upstream_url` (checked against the private-network rules) and may reference an
// @Description	`upstream_credential_id`; a hosted registry has neither and needs a license that
// @Description	includes hosted registries. The slug is immutable and never reused, even after
// @Description	the registry is removed.
// @Tags			registries
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string					true	"Tenant ID"
// @Param			body		body	createRegistryRequest	true	"Registry"
// @Success		201	{object}	registries.Registry
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission; quota_exceeded: the license does not include hosted registries"
// @Failure		409	{object}	ErrorEnvelope	"conflict: slug already used"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad slug, ecosystem, kind or upstream, or an unknown credential"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries [post]
func createRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req createRegistryRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		req.Slug = strings.TrimSpace(req.Slug)
		req.DisplayName = strings.TrimSpace(req.DisplayName)
		if req.DisplayName == "" {
			req.DisplayName = req.Slug
		}
		kind := registries.Kind(req.Kind)

		addressing, ok := registries.AddressingFor(req.Ecosystem, req.Settings)
		if !ok {
			validationFailure(c, "ecosystem", "must be one of "+strings.Join(registries.Ecosystems, ", "))
			return
		}
		if kind != registries.KindMirror && kind != registries.KindHosted {
			validationFailure(c, "kind", "must be mirror or hosted")
			return
		}
		if err := registries.ValidateSlugFor(addressing, req.Slug); err != nil {
			writeRegistryError(c, err, "create registry")
			return
		}
		if !checkDisplayName(c, req.DisplayName) {
			return
		}
		switch kind {
		case registries.KindMirror:
			if !checkUpstreamURL(c, req.UpstreamURL) {
				return
			}
			if req.UpstreamCredentialID != "" && !checkCredentialRef(c, deps, tenantID, req.UpstreamCredentialID) {
				return
			}
		case registries.KindHosted:
			if req.UpstreamURL != "" || req.UpstreamCredentialID != "" {
				validationFailure(c, "kind", "hosted registries have no upstream: omit upstream_url and upstream_credential_id")
				return
			}
			if !requireHostedLicense(c, deps) {
				return
			}
		}

		created, err := deps.Registries.Create(c.Request.Context(), registries.Registry{
			TenantID: tenantID, Ecosystem: req.Ecosystem, Kind: kind, Slug: req.Slug,
			DisplayName: req.DisplayName, Settings: req.Settings,
			UpstreamURL: req.UpstreamURL, UpstreamCredentialID: req.UpstreamCredentialID,
		})
		if err != nil {
			writeRegistryError(c, err, "create registry")
			return
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryCreate, created, "")
		c.JSON(http.StatusCreated, created)
	}
}

// requireHostedLicense writes a 403 quota_exceeded and returns false unless
// the principal's organization is licensed for hosted registries. A failed
// lookup denies: this gates a paid capability.
func requireHostedLicense(c *gin.Context, deps Deps) bool {
	licensed := false
	if deps.Entitlement != nil {
		var err error
		licensed, err = deps.Entitlement.HasFeature(c.Request.Context(), PrincipalFrom(c).OrganizationID, entitlement.FeatureHostedRegistry)
		if err != nil {
			WriteInternalError(c, err, "entitlement lookup")
			return false
		}
	}
	if !licensed {
		WriteError(c, http.StatusForbidden, CodeQuotaExceeded, "creating a hosted registry requires a license that includes hosted registries")
		return false
	}
	return true
}

// listRegistriesHandler lists a tenant's registries.
//
// @Summary		List registries
// @Description	Requires the `upstreams:read` permission on `tenant_id`, the permission that gates
// @Description	listing a tenant's upstreams. Lists active registries unless `state` says otherwise.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			ecosystem	query	string	false	"Only this ecosystem"
// @Param			kind		query	string	false	"Only this kind"	Enums(mirror, hosted)
// @Param			state		query	string	false	"Lifecycle state (default active)"	Enums(active, removed)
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
			Ecosystem: c.Query("ecosystem"), Kind: registries.Kind(c.Query("kind")),
			State: registries.State(c.Query("state")), Cursor: c.Query("cursor"),
		}
		if filter.Ecosystem != "" && !registries.ValidEcosystem(filter.Ecosystem) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "unknown ecosystem")
			return
		}
		if filter.Kind != "" && filter.Kind != registries.KindMirror && filter.Kind != registries.KindHosted {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "kind must be mirror or hosted")
			return
		}
		if filter.State != "" && filter.State != registries.StateActive && filter.State != registries.StateRemoved {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "state must be active or removed")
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
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": paginationMeta{NextCursor: page.NextCursor, HasMore: page.HasMore},
		})
	}
}

// getRegistryHandler returns one registry, including a removed one.
//
// @Summary		Get a registry
// @Description	Requires the `upstreams:read` permission on `tenant_id`.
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
		c.JSON(http.StatusOK, r)
	}
}

// updateRegistryHandler changes a registry's mutable fields.
//
// @Summary		Update a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Only the fields present
// @Description	change. `slug`, `ecosystem`, `kind` and `addressing` are immutable and a 422 if sent.
// @Description	A removed registry is a 404.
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
// @Failure		422	{object}	ErrorEnvelope	"validation_error: immutable field sent, no fields given, or an invalid value"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id} [patch]
func updateRegistryHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		raw, err := c.GetRawData()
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
		if req.DisplayName == nil && req.Settings == nil && req.UpstreamURL == nil && req.UpstreamCredentialID == nil {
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
		u := registries.Update{
			Settings: req.Settings, UpstreamURL: req.UpstreamURL, UpstreamCredentialID: req.UpstreamCredentialID,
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
		if req.UpstreamURL != nil && !checkUpstreamURL(c, *req.UpstreamURL) {
			return
		}
		if req.UpstreamCredentialID != nil && *req.UpstreamCredentialID != "" &&
			!checkCredentialRef(c, deps, tenantID, *req.UpstreamCredentialID) {
			return
		}

		updated, err := deps.Registries.Update(ctx, tenantID, current.ID, u)
		if err != nil {
			writeRegistryError(c, err, "update registry")
			return
		}
		recordRegistryAudit(c, deps, audit.ActionRegistryUpdate, updated, changedFields(req))
		c.JSON(http.StatusOK, updated)
	}
}

// changedFields lists which fields an update touched, never their values.
func changedFields(req updateRegistryRequest) string {
	var fields []string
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
	return " changed=" + strings.Join(fields, ",")
}

// deleteRegistryHandler soft-deletes a registry.
//
// @Summary		Remove a registry
// @Description	Requires the `registries:admin` permission on `tenant_id`. Soft delete: the registry
// @Description	stops serving at once but the row is kept, so its slug is never reused.
// @Description	Removing an already removed registry is a no-op. Allowed for hosted registries
// @Description	whatever the license state.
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
		recordRegistryAudit(c, deps, audit.ActionRegistryDelete, removed, "")
		c.AbortWithStatus(http.StatusNoContent)
	}
}
