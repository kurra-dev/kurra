package rbac

import (
	"context"
	"errors"
	"sort"
)

// PermissionSource is the part of Store that MissingFrom reads.
type PermissionSource interface {
	PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error)
}

// SystemRoleSource is the part of Store that HoldsSystemRole reads.
type SystemRoleSource interface {
	GetSystemRoleByName(ctx context.Context, name string) (Role, error)
}

// MissingFrom returns the permission keys of roleID that are not in held,
// sorted. A holder of the system admin role holds every permission, so
// holderIsSystemAdmin yields nil without reading the role. A role with no
// permissions, or one the source does not know, yields nil when the source
// reports no error; an error from the source is returned as is.
func MissingFrom(ctx context.Context, src PermissionSource, held map[string]struct{}, holderIsSystemAdmin bool, roleID string) ([]string, error) {
	if holderIsSystemAdmin {
		return nil, nil
	}
	perms, err := src.PermissionsForRole(ctx, roleID)
	if err != nil {
		return nil, err
	}
	var missing []string
	for k := range perms {
		if _, ok := held[k]; !ok {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// HoldsSystemRole reports whether roleID is the id of the system role
// called name. An empty roleID, or a name that is not a system role, is
// false; any other lookup error is returned.
func HoldsSystemRole(ctx context.Context, src SystemRoleSource, name, roleID string) (bool, error) {
	if roleID == "" {
		return false, nil
	}
	role, err := src.GetSystemRoleByName(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return role.ID == roleID, nil
}
