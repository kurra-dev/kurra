package api

import (
	"encoding/json"
	"net/http"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

type createProjectRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type createTokenRequest struct {
	Name      string `json:"name"`
	ProjectID string `json:"project_id,omitempty"`
	Role      string `json:"role"`
}

// createProjectHandler creates a project under an existing tenant.
// Creating the tenant itself isn't exposed over HTTP in this milestone —
// see cmd/cachegate's bootstrap step and the product scope doc's Phase 1 plan
// for why self-serve tenant creation is deferred.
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

		// token.Plaintext is returned exactly once, here — it's never
		// retrievable again after this response.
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
