package api

import (
	"net/http"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

var roleRank = map[tenancy.Role]int{
	tenancy.RoleReadOnly: 0,
	tenancy.RoleMember:   1,
	tenancy.RoleAdmin:    2,
}

// requireRole wraps h, rejecting requests whose principal's role ranks
// below min. See the architecture doc for why this only gates the admin API.
func requireRole(min tenancy.Role, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if roleRank[principalFrom(r).Role] < roleRank[min] {
			http.Error(w, "insufficient role", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// sameTenant reports whether the principal belongs to tenantID, writing a
// 403 and returning false if not.
func sameTenant(w http.ResponseWriter, r *http.Request, tenantID string) bool {
	if principalFrom(r).TenantID != tenantID {
		http.Error(w, "tenant mismatch", http.StatusForbidden)
		return false
	}
	return true
}
