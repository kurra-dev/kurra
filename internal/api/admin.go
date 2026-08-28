package api

import (
	"encoding/json"
	"net/http"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

type createTenantRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type settingsRequest struct {
	Settings map[string]any `json:"settings"`
}

type createUpstreamRequest struct {
	Name         string `json:"name"`
	Hostname     string `json:"hostname"`
	UpstreamHost string `json:"upstream_host"`
	Ecosystem    string `json:"ecosystem"`
}

type createProjectRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type createTokenRequest struct {
	Name      string `json:"name"`
	ProjectID string `json:"project_id,omitempty"`
	Role      string `json:"role"`
}

// createProjectHandler creates a project under an existing tenant. Tenant
// creation itself isn't exposed over HTTP — see the architecture doc.
func createProjectHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		var req createProjectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		project, err := deps.Tenancy.CreateProject(r.Context(), tenantID, req.Name, req.Slug)
		if err != nil {
			http.Error(w, "create project failed", http.StatusInternalServerError)
			return
		}

		writeJSON(w, http.StatusCreated, project)
	}
}

func createTokenHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		var req createTokenRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		role := tenancy.Role(req.Role)
		if role != tenancy.RoleAdmin && role != tenancy.RoleMember && role != tenancy.RoleReadOnly {
			http.Error(w, "role must be admin, member, or read_only", http.StatusBadRequest)
			return
		}

		principal := principalFrom(r)
		token, err := deps.Tokens.CreateToken(r.Context(), tenantID, req.ProjectID, req.Name, role, principal.UserID)
		if err != nil {
			http.Error(w, "create token failed", http.StatusInternalServerError)
			return
		}

		// token.Plaintext is only ever returned here, once.
		writeJSON(w, http.StatusCreated, token)
	}
}

func revokeTokenHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		if err := deps.Tokens.RevokeToken(r.Context(), tenantID, r.PathValue("tokenID")); err != nil {
			http.Error(w, "revoke failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func tenantUsageHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		counters, err := deps.Usage.TenantUsage(r.Context(), tenantID)
		if err != nil {
			http.Error(w, "usage lookup failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, counters)
	}
}

// createOrgTenantHandler creates a tenant within an existing organization —
// self-serve, unlike creating an organization itself, which stays
// bootstrap-only (see cmd/cachegate/main.go's bootstrap), same reasoning
// as tenant creation not being self-serve before organizations existed.
func createOrgTenantHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		orgID := r.PathValue("orgID")
		if !sameOrg(w, r, orgID) {
			return
		}

		var req createTenantRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		tenant, err := deps.Tenancy.CreateTenant(r.Context(), orgID, req.Name, req.Slug)
		if err != nil {
			http.Error(w, "create tenant failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, tenant)
	}
}

func getOrgSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		orgID := r.PathValue("orgID")
		if !sameOrg(w, r, orgID) {
			return
		}

		organization, err := deps.Org.GetOrganization(r.Context(), orgID)
		if err != nil {
			http.Error(w, "organization lookup failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, organization.Settings)
	}
}

func putOrgSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		orgID := r.PathValue("orgID")
		if !sameOrg(w, r, orgID) {
			return
		}

		var req settingsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := deps.Org.SetSettings(r.Context(), orgID, req.Settings); err != nil {
			http.Error(w, "set organization settings failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// getTenantSettingsHandler returns the tenant's *effective* settings — its
// own settings with the organization's value winning per key on conflict.
// See tenancy.EffectiveSettings.
func getTenantSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		effective, err := tenancy.EffectiveSettings(r.Context(), deps.Tenancy, deps.Org, tenantID)
		if err != nil {
			http.Error(w, "settings lookup failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, effective)
	}
}

// putTenantSettingsHandler sets the tenant's own settings — not what
// GET returns, which is the effective (organization-overridden) view.
func putTenantSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		var req settingsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := deps.Tenancy.SetTenantSettings(r.Context(), tenantID, req.Settings); err != nil {
			http.Error(w, "set tenant settings failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func createUpstreamHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		var req createUpstreamRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if req.Ecosystem != "docker" && req.Ecosystem != "helm" {
			http.Error(w, "ecosystem must be docker or helm", http.StatusBadRequest)
			return
		}

		up, err := deps.Upstreams.CreateUpstream(r.Context(), tenantID, req.Name, req.Hostname, req.UpstreamHost, req.Ecosystem)
		if err != nil {
			http.Error(w, "create upstream failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, up)
	}
}

func listUpstreamsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		ups, err := deps.Upstreams.ListUpstreams(r.Context(), tenantID)
		if err != nil {
			http.Error(w, "list upstreams failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, ups)
	}
}

func deleteUpstreamHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.PathValue("tenantID")
		if !sameTenant(w, r, tenantID) {
			return
		}

		if err := deps.Upstreams.DeleteUpstream(r.Context(), tenantID, r.PathValue("upstreamID")); err != nil {
			http.Error(w, "delete upstream failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
