package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type createUpstreamCredentialRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Scheme      string `json:"scheme"` // "basic" | "bearer" | "raw"
	Username    string `json:"username,omitempty"`
	Secret      string `json:"secret"`
	// AllowedUpstreams are the upstream URL prefixes the credential may be
	// sent to (1 to 25, http or https, no user info, query or fragment).
	AllowedUpstreams []string `json:"allowed_upstreams"`
	// UpstreamRateLimit caps the calls kurra makes with the credential, from
	// every mirror that uses it, artifact fetches and metadata reads together.
	// It only lowers what kurra sends.
	UpstreamRateLimit *upstreamRateLimitRequest `json:"upstream_rate_limit,omitempty"`
} //@name CreateUpstreamCredentialRequest

// updateUpstreamCredentialRequest changes only the fields present. The
// secret is write-only, so a rotation is a PATCH that carries a new one.
// Adding or replacing an allowed upstream needs the secret in the same
// request; removing one does not.
type updateUpstreamCredentialRequest struct {
	Name             *string   `json:"name,omitempty"`
	Description      *string   `json:"description,omitempty"`
	Scheme           *string   `json:"scheme,omitempty"`
	Username         *string   `json:"username,omitempty"`
	Secret           *string   `json:"secret,omitempty"`
	AllowedUpstreams *[]string `json:"allowed_upstreams,omitempty"`
	// UpstreamRateLimit replaces the credential's rate limit; null removes it.
	UpstreamRateLimit *upstreamRateLimitRequest `json:"upstream_rate_limit,omitempty" extensions:"x-nullable"`

	// rateLimitSent is whether upstream_rate_limit was in the body, null
	// included.
	rateLimitSent bool
} //@name UpdateUpstreamCredentialRequest

// UnmarshalJSON notes whether upstream_rate_limit was sent, so a null that
// removes the limit differs from leaving it out.
func (r *updateUpstreamCredentialRequest) UnmarshalJSON(b []byte) error {
	type plain updateUpstreamCredentialRequest
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(b, &present); err != nil {
		return err
	}
	_, r.rateLimitSent = present["upstream_rate_limit"]
	return nil
}

// upstreamRateLimitRequest caps the calls kurra makes with an upstream
// credential, from every mirror that uses it, artifact fetches and metadata
// reads together. It only ever lowers what kurra sends: the deployment's own
// upstream limits still apply.
type upstreamRateLimitRequest struct {
	// RequestsPerSecond is the sustained rate: more than 0, at most 10000,
	// fractions allowed (0.5 is one call every two seconds).
	RequestsPerSecond *float64 `json:"requests_per_second"`
	// Burst is how many calls may go at once after a quiet spell, 1 to
	// 10000. It defaults to requests_per_second rounded up.
	Burst *int `json:"burst,omitempty"`
} //@name UpstreamRateLimitRequest

// rateLimitOf is req as the store takes it, its burst filled in. A missing
// rate is an *upstreamcred.InvalidError; the store checks the ranges.
func rateLimitOf(req upstreamRateLimitRequest) (*upstreamcred.RateLimit, error) {
	if req.RequestsPerSecond == nil {
		return nil, &upstreamcred.InvalidError{Field: "upstream_rate_limit.requests_per_second", Message: "is required"}
	}
	lim := upstreamcred.RateLimit{RequestsPerSecond: *req.RequestsPerSecond}
	if req.Burst != nil {
		lim.Burst = *req.Burst
	} else {
		lim.Burst = upstreamcred.DefaultBurst(lim.RequestsPerSecond)
	}
	return &lim, lim.Validate()
}

// rateLimitAuditValue is a credential's rate limit as an audit value, null
// for none.
func rateLimitAuditValue(l *upstreamcred.RateLimit) any {
	if l == nil {
		return nil
	}
	return map[string]any{"requests_per_second": l.RequestsPerSecond, "burst": l.Burst}
}

// upstreamCredentialAuditMetadata is a credential's identity for an audit
// event. The secret is never included.
func upstreamCredentialAuditMetadata(cred upstreamcred.Credential) map[string]any {
	return map[string]any{
		"credential_id": cred.ID,
		"name":          cred.Name,
		"scheme":        cred.Scheme,
	}
}

// writeUpstreamCredentialError maps the store's sentinel errors to the
// admin API's shared error shapes.
func writeUpstreamCredentialError(c *gin.Context, err error, what string) {
	var invalid *upstreamcred.InvalidError
	var inUse *upstreamcred.InUseError
	var bindingInUse *upstreamcred.BindingInUseError
	switch {
	case errors.As(err, &bindingInUse):
		details := make([]FieldError, len(bindingInUse.RegistryIDs))
		for i, id := range bindingInUse.RegistryIDs {
			details[i] = FieldError{Field: "registry_id", Message: id}
		}
		WriteError(c, http.StatusConflict, CodeConflict,
			"registries still use an upstream outside the new allowed_upstreams; repoint or detach them first", details...)
	case errors.As(err, &invalid):
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, invalid.Field+" "+invalid.Message,
			FieldError{Field: invalid.Field, Message: invalid.Message})
	case errors.Is(err, upstreamcred.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "upstream credential not found")
	case errors.Is(err, upstreamcred.ErrNameTaken):
		WriteError(c, http.StatusConflict, CodeConflict, "an upstream credential with this name already exists",
			FieldError{Field: "name", Message: "already in use"})
	case errors.As(err, &inUse):
		details := make([]FieldError, len(inUse.RegistryIDs))
		for i, id := range inUse.RegistryIDs {
			details[i] = FieldError{Field: "registry_id", Message: id}
		}
		WriteError(c, http.StatusConflict, CodeConflict,
			"upstream credential is still referenced by registries; detach it from them first", details...)
	default:
		WriteInternalError(c, err, what)
	}
}

func recordUpstreamCredentialAudit(c *gin.Context, deps Deps, action, tenantID string, meta map[string]any) {
	if deps.Audit == nil {
		return
	}
	event := newAuditEvent(c, action)
	event.TenantID = tenantID
	for k, v := range meta {
		event.Metadata[k] = v
	}
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// createUpstreamCredentialHandler creates a named upstream credential that
// mirror registries can reference.
//
// @Summary		Create an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. The secret is
// @Description	write-only: never echoed back, here or by any other endpoint. `allowed_upstreams` is
// @Description	required: the URL prefixes (1 to 25) the credential may be sent to. A registry can use the
// @Description	credential only when its `upstream_url` equals one or lies below it on a path-segment boundary.
// @Description	`upstream_rate_limit` (optional) caps the calls kurra makes with the credential, from every
// @Description	mirror that uses it, artifacts and metadata together: `requests_per_second` (more than 0, at
// @Description	most 10000, fractions allowed) and `burst` (1 to 10000, default the rate rounded up). It only
// @Description	lowers what kurra sends; the deployment's own upstream limits still apply.
// @Tags			upstream-credentials
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string								true	"Tenant ID"
// @Param			body		body	createUpstreamCredentialRequest	true	"Credential"
// @Success		201	{object}	upstreamcred.Credential
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		409	{object}	ErrorEnvelope	"conflict: name already in use"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: bad name/scheme, missing username/secret, missing or invalid allowed_upstreams, or an invalid upstream_rate_limit"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials [post]
func createUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req createUpstreamCredentialRequest
		if !BindJSON(c, &req) {
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		allowed, err := upstreamcred.NormalizeAllowed(req.AllowedUpstreams)
		if err != nil {
			writeUpstreamCredentialError(c, err, "create upstream credential")
			return
		}
		var rateLimit *upstreamcred.RateLimit
		if req.UpstreamRateLimit != nil {
			if rateLimit, err = rateLimitOf(*req.UpstreamRateLimit); err != nil {
				writeUpstreamCredentialError(c, err, "create upstream credential")
				return
			}
		}

		cred, err := deps.UpstreamCredentials.Create(c.Request.Context(), tenantID, upstreamcred.New{
			Name: req.Name, Description: req.Description, Scheme: req.Scheme,
			Username: req.Username, Secret: req.Secret, AllowedUpstreams: allowed,
			UpstreamRateLimit: rateLimit,
		})
		if err != nil {
			writeUpstreamCredentialError(c, err, "create upstream credential")
			return
		}
		meta := upstreamCredentialAuditMetadata(cred)
		meta["allowed_upstreams"] = nonNilStrings(cred.AllowedUpstreams)
		if cred.Description != "" {
			meta["description"] = cred.Description
		}
		if cred.Username != "" {
			meta["username"] = cred.Username
		}
		if cred.UpstreamRateLimit != nil {
			meta["upstream_rate_limit"] = rateLimitAuditValue(cred.UpstreamRateLimit)
		}
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialCreate, tenantID, meta)
		c.JSON(http.StatusCreated, cred)
	}
}

// listUpstreamCredentialsHandler lists a tenant's upstream credentials.
//
// @Summary		List upstream credentials
// @Description	Requires the `credentials:read` permission on `tenant_id`. Secrets are never included.
// @Description	Each credential carries `registries` (every registry referencing it, any state) and
// @Description	`used_by_count` (the active ones), computed with one query for the whole page.
// @Description	Ordered by name, then id. With neither `limit` nor `cursor` the list is returned in one go
// @Description	(up to 1000 credentials); sending either pages it (default 50, max 200). `meta.total`
// @Description	counts every credential matching `q` and `scheme`, whatever the page.
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			q			query	string	false	"Case-insensitive substring of the name or description (literal: % and _ carry no meaning), at most 200 characters"
// @Param			scheme		query	[]string	false	"Only these schemes; repeat the parameter or comma-separate"	Enums(basic, bearer, raw)	collectionFormat(multi)
// @Param			cursor		query	string	false	"Opaque pagination cursor from a prior response's meta.next_cursor"
// @Param			limit		query	int		false	"Page size (default 50, max 200); sending it selects paged mode"
// @Success		200	{object}	object{data=[]upstreamcred.Credential,meta=upstreamCredentialListMeta}
// @Failure		400	{object}	ErrorEnvelope	"bad_request: invalid cursor"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: unknown scheme or an overlong q"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials [get]
func listUpstreamCredentialsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		limit, _ := strconv.Atoi(c.Query("limit"))
		filter := upstreamcred.ListFilter{
			Cursor: c.Query("cursor"), Limit: limit,
			All: c.Query("limit") == "" && c.Query("cursor") == "",
			Q:   strings.TrimSpace(c.Query("q")),
		}
		if len(filter.Q) > maxCredentialQueryLen {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "q is too long",
				FieldError{Field: "q", Message: "must be at most " + strconv.Itoa(maxCredentialQueryLen) + " characters"})
			return
		}
		for _, raw := range c.QueryArray("scheme") {
			for _, s := range strings.Split(raw, ",") {
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				if !upstreamcred.ValidScheme(s) {
					WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "scheme must be basic, bearer, or raw",
						FieldError{Field: "scheme", Message: "must be basic, bearer, or raw"})
					return
				}
				if !slices.Contains(filter.Schemes, s) {
					filter.Schemes = append(filter.Schemes, s)
				}
			}
		}

		page, err := deps.UpstreamCredentials.List(c.Request.Context(), tenantID, filter)
		if errors.Is(err, pagination.ErrInvalidCursor) {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "list upstream credentials")
			return
		}
		if page.Records == nil {
			page.Records = []upstreamcred.Credential{}
		}
		c.JSON(http.StatusOK, gin.H{
			"data": page.Records,
			"meta": upstreamCredentialListMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, Total: page.Total},
		})
	}
}

// maxCredentialQueryLen bounds the list's q parameter.
const maxCredentialQueryLen = 200

// upstreamCredentialListMeta is paginationMeta plus the filtered total.
type upstreamCredentialListMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	// Total counts every credential matching the filters, whatever the page.
	Total int `json:"total"`
} //@name UpstreamCredentialListMeta

// getUpstreamCredentialHandler returns one upstream credential's metadata.
//
// @Summary		Get an upstream credential
// @Description	Requires the `credentials:read` permission on `tenant_id`. The secret is never included.
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			upstream_credential_id	path	string	true	"Upstream credential ID"
// @Success		200	{object}	upstreamcred.Credential
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [get]
func getUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		cred, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, c.Param("upstream_credential_id"))
		if err != nil {
			writeUpstreamCredentialError(c, err, "get upstream credential")
			return
		}
		c.JSON(http.StatusOK, cred)
	}
}

// updateUpstreamCredentialHandler renames a credential or rotates its secret.
//
// @Summary		Update an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. Only the fields present
// @Description	change; send `secret` to rotate it, which sets `secret_rotated_at` (a rename or any other
// @Description	edit does not). Registries referencing the credential pick up the new secret on their
// @Description	next upstream fetch. `allowed_upstreams` replaces the list of URL prefixes the credential
// @Description	may be sent to: removing entries needs nothing more, but adding or replacing one requires
// @Description	`secret` in the same request (422 otherwise), and it is refused with 409 while a registry
// @Description	in any state would be left outside the new list. `upstream_rate_limit` replaces the
// @Description	credential's rate limit (see the create endpoint), `null` removes it; every mirror using
// @Description	the credential applies the change on its next upstream call.
// @Tags			upstream-credentials
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string								true	"Tenant ID"
// @Param			upstream_credential_id	path	string								true	"Upstream credential ID"
// @Param			body					body	updateUpstreamCredentialRequest	true	"Fields to change"
// @Success		200	{object}	upstreamcred.Credential
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: name already in use, or registries still use an upstream outside the new allowed_upstreams"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: no fields given, an invalid value, or allowed_upstreams widened without secret"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [patch]
func updateUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req updateUpstreamCredentialRequest
		if !BindJSON(c, &req) {
			return
		}
		if req.Name == nil && req.Description == nil && req.Scheme == nil && req.Username == nil && req.Secret == nil && req.AllowedUpstreams == nil &&
			!req.rateLimitSent {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "no fields to update",
				FieldError{Field: "body", Message: "must contain at least one field to change"})
			return
		}
		if req.Name != nil {
			trimmed := strings.TrimSpace(*req.Name)
			req.Name = &trimmed
		}
		var allowed *[]string
		if req.AllowedUpstreams != nil {
			list, err := upstreamcred.NormalizeAllowed(*req.AllowedUpstreams)
			if err != nil {
				writeUpstreamCredentialError(c, err, "update upstream credential")
				return
			}
			allowed = &list
		}
		var rateLimit *upstreamcred.RateLimit
		if req.rateLimitSent {
			// null removes the limit: the store clears it for a zero one.
			rateLimit = &upstreamcred.RateLimit{}
			if req.UpstreamRateLimit != nil {
				var err error
				if rateLimit, err = rateLimitOf(*req.UpstreamRateLimit); err != nil {
					writeUpstreamCredentialError(c, err, "update upstream credential")
					return
				}
			}
		}

		id := c.Param("upstream_credential_id")
		previous, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, id)
		if err != nil {
			writeUpstreamCredentialError(c, err, "update upstream credential")
			return
		}
		cred, err := deps.UpstreamCredentials.Update(c.Request.Context(), tenantID, id, upstreamcred.Update{
			Name: req.Name, Description: req.Description, Scheme: req.Scheme,
			Username: req.Username, Secret: req.Secret, AllowedUpstreams: allowed,
			UpstreamRateLimit: rateLimit,
		})
		if err != nil {
			writeUpstreamCredentialError(c, err, "update upstream credential")
			return
		}
		// What a mirror fetched with the old secret may not be what the new
		// one is shown.
		if req.Secret != nil || req.Scheme != nil || req.Username != nil {
			for _, r := range cred.Registries {
				invalidateRegistryUpstream(deps, tenantID, r.ID)
			}
		}
		ch := audit.Changes{}
		ch.Set("name", previous.Name, cred.Name)
		ch.Set("description", previous.Description, cred.Description)
		ch.Set("scheme", previous.Scheme, cred.Scheme)
		ch.Set("username", previous.Username, cred.Username)
		ch.SetSensitive("secret", req.Secret != nil)
		ch.Set("allowed_upstreams", nonNilStrings(previous.AllowedUpstreams), nonNilStrings(cred.AllowedUpstreams))
		ch.Set("upstream_rate_limit", rateLimitAuditValue(previous.UpstreamRateLimit), rateLimitAuditValue(cred.UpstreamRateLimit))
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialUpdate, tenantID,
			ch.Apply(upstreamCredentialAuditMetadata(cred)))
		c.JSON(http.StatusOK, cred)
	}
}

// deleteUpstreamCredentialHandler removes an upstream credential nothing
// references.
//
// @Summary		Delete an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. Refused with 409 while any
// @Description	registry references the credential, removed and purged ones included; the response lists
// @Description	their ids in `details` (`field: "registry_id"`, `message: <id>`). The error envelope has no
// @Description	structured field beyond `details`, so the states are on the credential itself:
// @Description	`registries` on GET returns `{id, state}` for each.
// @Tags			upstream-credentials
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string	true	"Tenant ID"
// @Param			upstream_credential_id	path	string	true	"Upstream credential ID"
// @Success		204	"no body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		409	{object}	ErrorEnvelope	"conflict: still referenced by registries"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id} [delete]
func deleteUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		id := c.Param("upstream_credential_id")
		cred, err := deps.UpstreamCredentials.Get(c.Request.Context(), tenantID, id)
		if err != nil {
			writeUpstreamCredentialError(c, err, "delete upstream credential")
			return
		}
		if err := deps.UpstreamCredentials.Delete(c.Request.Context(), tenantID, id); err != nil {
			writeUpstreamCredentialError(c, err, "delete upstream credential")
			return
		}
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialDelete, tenantID, upstreamCredentialAuditMetadata(cred))
		c.AbortWithStatus(http.StatusNoContent)
	}
}
