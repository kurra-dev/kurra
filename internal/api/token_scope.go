package api

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

const escalationTokenMessage = "you cannot grant a token permissions you do not hold yourself"

// tokenScopeFromRequest validates what a token is requested with and returns
// its scope. It writes the response and reports false when:
//   - no permission is requested, or one the caller does not hold: a token
//     may only carry what its creator can do, whether the creator is a
//     session or another token;
//   - a registry does not exist in the tenant, or is outside the caller's own
//     registries;
//   - registries are chosen but a permission is not tied to one registry.
//
// No registry_ids means every registry of the tenant, as it always has, unless
// the caller is itself limited to chosen registries: all would widen that, so
// the new token inherits the caller's registries instead.
func tokenScopeFromRequest(c *gin.Context, deps Deps, tenantID string, requestedPermissions, requestedRegistries []string) (auth.TokenScope, bool) {
	return tokenScopeFromRequestWith(c, deps, tenantID, requestedPermissions, requestedRegistries, tokenCreateRefusals(c))
}

// refusalRecorder audits a refused grant. reason is a stable, short code;
// meta, which may be nil, is the refusal's audit metadata.
type refusalRecorder func(reason string, meta map[string]any)

// tokenCreateRefusals records refusals as token.create_refused.
func tokenCreateRefusals(c *gin.Context) refusalRecorder {
	return func(reason string, meta map[string]any) { recordTokenCreateRefused(c, reason, meta) }
}

// tokenScopeFromRequestWith is tokenScopeFromRequest recording its refusals
// through refuse.
func tokenScopeFromRequestWith(c *gin.Context, deps Deps, tenantID string, requestedPermissions, requestedRegistries []string, refuse refusalRecorder) (auth.TokenScope, bool) {
	keys, ok := grantablePermissionsWith(c, requestedPermissions, refuse)
	if !ok {
		return auth.TokenScope{}, false
	}
	principal := PrincipalFrom(c)

	ids := dedupeSorted(requestedRegistries)
	callerLimited := principal.RegistryScope == auth.RegistryScopeSelected
	if len(ids) == 0 && callerLimited {
		for id := range principal.RegistryIDs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	}
	if len(ids) == 0 {
		return auth.TokenScope{Permissions: keys, RegistryScope: auth.RegistryScopeAll}, true
	}

	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "registry_ids must be registry ids",
				FieldError{Field: "registry_ids", Message: id + " is not a registry id"})
			return auth.TokenScope{}, false
		}
		if callerLimited && !mayUseRegistry(principal, id) {
			refuse("registry_not_held", map[string]any{"registry_id": id})
			WriteError(c, http.StatusForbidden, CodePermissionEscalation, "you cannot grant a token a registry you cannot use yourself",
				FieldError{Field: "registry_ids", Message: id})
			return auth.TokenScope{}, false
		}
		if deps.Registries == nil {
			WriteInternalError(c, errors.New("no registry store"), "token registries")
			return auth.TokenScope{}, false
		}
		if _, err := deps.Registries.Get(c.Request.Context(), tenantID, id); err != nil {
			if errors.Is(err, registries.ErrNotFound) {
				WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "registry not found",
					FieldError{Field: "registry_ids", Message: id + " was not found in this tenant"})
				return auth.TokenScope{}, false
			}
			WriteInternalError(c, err, "token registries")
			return auth.TokenScope{}, false
		}
	}

	var tenantWide []FieldError
	for _, k := range keys {
		if !rbac.IsRegistryScoped(k) {
			tenantWide = append(tenantWide, FieldError{Field: "permissions", Message: k + " is not tied to a registry; choose no registries to use it"})
		}
	}
	if len(tenantWide) > 0 {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "a token limited to registries can only hold registry permissions", tenantWide...)
		return auth.TokenScope{}, false
	}
	return auth.TokenScope{Permissions: keys, RegistryScope: auth.RegistryScopeSelected, RegistryIDs: ids}, true
}

// refuseTokenMinting stops a caller minting a personal token without
// tokens:self, and a bearer caller without tokens:write as well: without
// the latter a narrowly scoped token, such as a CI pull token, could mint a
// longer-lived copy of itself that survives the original's revocation.
func refuseTokenMinting(c *gin.Context) bool {
	principal := PrincipalFrom(c)
	if !HasPermission(principal, rbac.PermissionTokensSelf) {
		recordTokenCreateRefused(c, "tokens_self_required", nil)
		WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
		return true
	}
	if principal.TokenID == "" || HasPermission(principal, rbac.PermissionTokensWrite) {
		return false
	}
	recordTokenCreateRefused(c, "tokens_write_required", nil)
	WriteError(c, http.StatusForbidden, CodeForbidden, "this token cannot create tokens")
	return true
}

// tokenNameProblem checks a token name a caller supplies: it must not be
// blank and must not be the reserved bootstrap token name, in any case.
func tokenNameProblem(name string) *FieldError {
	trimmed := strings.TrimSpace(name)
	switch {
	case trimmed == "":
		return &FieldError{Field: "name", Message: "is required"}
	case strings.EqualFold(trimmed, auth.BootstrapTokenName):
		return &FieldError{Field: "name", Message: "is reserved"}
	}
	return nil
}

// grantablePermissions returns requested as a sorted, deduplicated list, or
// writes the response and reports false when it is empty or names a permission
// the caller does not hold.
func grantablePermissions(c *gin.Context, requested []string) ([]string, bool) {
	return grantablePermissionsWith(c, requested, tokenCreateRefusals(c))
}

func grantablePermissionsWith(c *gin.Context, requested []string, refuse refusalRecorder) ([]string, bool) {
	keys := dedupeSorted(requested)
	if len(keys) == 0 {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "at least one permission is required",
			FieldError{Field: "permissions", Message: "at least one permission is required"})
		return nil, false
	}
	principal := PrincipalFrom(c)
	var above []FieldError
	for _, k := range keys {
		if _, ok := principal.Permissions[k]; !ok {
			above = append(above, FieldError{Field: "permissions", Message: k})
		}
	}
	if len(above) > 0 {
		held := make([]string, len(above))
		for i, a := range above {
			held[i] = a.Message
		}
		refuse("permissions_not_held", map[string]any{"permissions": held})
		WriteError(c, http.StatusForbidden, CodePermissionEscalation, escalationTokenMessage, above...)
		return nil, false
	}
	return keys, true
}

// tokenAuditMetadata is a minted token's audit metadata: its id, name, role,
// scope and expiry, never its plaintext.
func tokenAuditMetadata(token auth.Token, role string, scope auth.TokenScope) map[string]any {
	m := map[string]any{
		"token_id":       token.ID,
		"name":           token.Name,
		"role":           role,
		"permissions":    append([]string{}, scope.Permissions...),
		"registry_scope": string(auth.RegistryScopeAll),
	}
	if scope.RegistryScope == auth.RegistryScopeSelected {
		m["registry_scope"] = string(auth.RegistryScopeSelected)
		m["registry_ids"] = append([]string{}, scope.RegistryIDs...)
	}
	if token.ExpiresAt != nil {
		m["expires_at"] = token.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return m
}

func dedupeSorted(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, k := range in {
		if k == "" {
			continue
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
