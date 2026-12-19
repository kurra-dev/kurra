package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// The members endpoints (users and their sessions) layer extra rules onto
// the plain tenancy.Store operations: the last-admin guard, the escalation
// rule, the seat limit and revoking a removed member's access. They need
// tenancy.MemberStore; the handlers that write memberships, invites or
// users refuse to run without it rather than skip those rules.

// SSOGrantSource reports which tenant memberships a single sign-on
// connection's rules granted. An edition provides it.
type SSOGrantSource interface {
	// SSOGrantedMemberships maps each of userIDs whose membership of tenantID
	// a connection granted, at the role it still holds, to the connection's
	// name. Users absent from the map were added by hand.
	SSOGrantedMemberships(ctx context.Context, tenantID string, userIDs []string) (map[string]string, error)
}

// SSOTenantAccess reports whether single sign-on's rules decide an
// organization's tenant access. An edition provides it.
type SSOTenantAccess interface {
	RulesDecideTenantAccess(ctx context.Context, organizationID string) (bool, error)
}

// refuseGrantWhileSSODecides writes a 409 and reports true when organizationID's
// tenant access is decided by single sign-on's rules: a grant by hand would
// sit beside them and contradict them. A failed lookup is a 500.
func refuseGrantWhileSSODecides(c *gin.Context, deps Deps, organizationID string) bool {
	if deps.SSOAccess == nil {
		return false
	}
	decides, err := deps.SSOAccess.RulesDecideTenantAccess(c.Request.Context(), organizationID)
	if err != nil {
		WriteInternalError(c, err, "single sign-on lookup")
		return true
	}
	if decides {
		WriteError(c, http.StatusConflict, CodeConflict,
			"single sign-on is on: each tenant's sign-in rules decide who gets into it, so access is not granted by hand; add a sign-in rule for the tenant instead")
		return true
	}
	return false
}

// errInviteWhileSSODecides refuses an invite issued before single sign-on's
// rules came to decide the organization's tenant access. The invite is kept.
var errInviteWhileSSODecides = errors.New("this organization's single sign-on rules decide who gets into its tenants, so the invite cannot be accepted: ask its administrator for access")

// inviteAcceptable is errInviteWhileSSODecides when an invite into
// organizationID may not be accepted now.
func inviteAcceptable(ctx context.Context, deps Deps, organizationID string) error {
	if deps.SSOAccess == nil {
		return nil
	}
	decides, err := deps.SSOAccess.RulesDecideTenantAccess(ctx, organizationID)
	if err != nil {
		return fmt.Errorf("single sign-on lookup: %w", err)
	}
	if decides {
		return errInviteWhileSSODecides
	}
	return nil
}

// refuseRoleChangeOfSSOGrant writes a 409 and reports true when userID's
// membership of tenantID was granted by single sign-on and its rules decide the
// organization's tenant access: a role set by hand would stop the rules
// managing the membership, so it would no longer follow the identity provider.
// A membership granted by hand can still be changed. A failed lookup is a 500.
func refuseRoleChangeOfSSOGrant(c *gin.Context, deps Deps, tenantID, userID string) bool {
	if deps.SSOAccess == nil || deps.SSOGrants == nil {
		return false
	}
	ctx := c.Request.Context()
	decides, err := deps.SSOAccess.RulesDecideTenantAccess(ctx, PrincipalFrom(c).OrganizationID)
	if err != nil {
		WriteInternalError(c, err, "single sign-on lookup")
		return true
	}
	if !decides {
		return false
	}
	granted, err := deps.SSOGrants.SSOGrantedMemberships(ctx, tenantID, []string{userID})
	if err != nil {
		WriteInternalError(c, err, "single sign-on grant lookup")
		return true
	}
	if _, ok := granted[userID]; ok {
		WriteError(c, http.StatusConflict, CodeConflict,
			"this member's role comes from single sign-on: change the tenant's sign-in rule instead")
		return true
	}
	return false
}

// markSSOGranted sets SSOConnection on the members a connection granted, in
// one lookup for the page.
func markSSOGranted(ctx context.Context, deps Deps, tenantID string, users []tenantUserResponse) error {
	if deps.SSOGrants == nil || len(users) == 0 {
		return nil
	}
	ids := make([]string, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	granted, err := deps.SSOGrants.SSOGrantedMemberships(ctx, tenantID, ids)
	if err != nil {
		return err
	}
	for i := range users {
		if name, ok := granted[users[i].ID]; ok {
			users[i].SSOConnection = &name
		}
	}
	return nil
}

// memberStoreOf returns deps.Tenancy as a MemberStore, nil when it is not.
func memberStoreOf(deps Deps) tenancy.MemberStore {
	ms, _ := deps.Tenancy.(tenancy.MemberStore)
	return ms
}

// requireMemberStore returns deps.Tenancy as a MemberStore. A store without
// one cannot enforce the member rules, so it answers 500 and returns false
// instead of falling back to unguarded writes.
func requireMemberStore(c *gin.Context, deps Deps) (tenancy.MemberStore, bool) {
	ms := memberStoreOf(deps)
	if ms == nil {
		slog.ErrorContext(c.Request.Context(), "member management unavailable: the tenancy store does not implement MemberStore")
		WriteError(c, http.StatusInternalServerError, CodeInternalError, "member management is unavailable")
		return nil, false
	}
	return ms, true
}

func validUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

// effectiveMaxMembers is the organization's seat limit: the license's when it
// sets one, else unlimited (0).
func effectiveMaxMembers(ctx context.Context, deps Deps, organizationID string) (int, error) {
	return tenancy.EffectiveMaxMembers(ctx, deps.Entitlement, organizationID)
}

func writeSeatLimit(c *gin.Context, lim *tenancy.SeatLimitError) {
	WriteError(c, http.StatusForbidden, CodeQuotaExceeded,
		fmt.Sprintf("organization has reached its member limit (%d of %d seats used)", lim.Used, lim.Limit))
}

// missingPermissions returns the permission keys of roleID that the caller
// does not hold, sorted. Holders of the system admin role hold every
// permission and are never escalating.
func missingPermissions(ctx context.Context, deps Deps, p auth.Principal, roleID string) ([]string, error) {
	if deps.RBAC == nil {
		return nil, errors.New("no rbac store")
	}
	// A scoped token keeps the role it was minted under but holds only its
	// subset, so the role says nothing about what it may grant.
	isAdmin := false
	if p.TokenPermissions == nil {
		var err error
		isAdmin, err = rbac.HoldsSystemRole(ctx, deps.RBAC, string(tenancy.RoleAdmin), p.RoleID)
		if err != nil {
			return nil, err
		}
	}
	return rbac.MissingFrom(ctx, deps.RBAC, p.Permissions, isAdmin, roleID)
}

// refuseEscalation writes the 403 permission_escalation response (one
// details entry per offending key, same shape as the custom roles API) and
// reports true when the caller lacks any permission of roleID.
func refuseEscalation(c *gin.Context, deps Deps, roleID, message string) bool {
	missing, err := missingPermissions(c.Request.Context(), deps, PrincipalFrom(c), roleID)
	if err != nil {
		WriteInternalError(c, err, "permission check")
		return true
	}
	if len(missing) == 0 {
		return false
	}
	details := make([]FieldError, len(missing))
	for i, k := range missing {
		details[i] = FieldError{Field: "permissions", Message: k}
	}
	WriteError(c, http.StatusForbidden, CodePermissionEscalation, message, details...)
	return true
}

const (
	escalationGrantMessage  = "you cannot grant a role with permissions you do not hold yourself"
	escalationModifyMessage = "you cannot change or remove a member whose role has permissions you do not hold yourself"
)

// resolveRoleForWrite resolves a role name to its role, writing the 422
// when the name is not a system role or one of the tenant's own.
func resolveRoleForWrite(c *gin.Context, deps Deps, tenantID, name string) (rbac.Role, bool) {
	if deps.RBAC == nil {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
			FieldError{Field: "role", Message: RoleValidationFieldMessage})
		return rbac.Role{}, false
	}
	role, err := deps.RBAC.ResolveRoleForTenant(c.Request.Context(), tenantID, name)
	if errors.Is(err, rbac.ErrNotFound) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, RoleValidationMessage,
			FieldError{Field: "role", Message: RoleValidationFieldMessage})
		return rbac.Role{}, false
	}
	if err != nil {
		WriteInternalError(c, err, "resolve role")
		return rbac.Role{}, false
	}
	return role, true
}

func recordAudit(c *gin.Context, deps Deps, event audit.Event) {
	if deps.Audit == nil {
		return
	}
	if err := deps.Audit.Record(c.Request.Context(), event); err != nil {
		slog.WarnContext(c.Request.Context(), "audit record failed", "err", err)
	}
}

// createTenantUserWithMembers is createTenantUserHandler on a MemberStore:
// the role is part of the call, an existing member is a 409 and the seat
// limit applies.
func createTenantUserWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, tenantID string) {
	var req createTenantUserRequest
	if !BindJSON(c, &req) {
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "email is required",
			FieldError{Field: "email", Message: "is required"})
		return
	}
	roleName := req.Role
	if roleName == "" {
		roleName = string(tenancy.RoleReader)
	}
	role, ok := resolveRoleForWrite(c, deps, tenantID, roleName)
	if !ok {
		return
	}
	if refuseEscalation(c, deps, role.ID, escalationGrantMessage) {
		return
	}

	ctx := c.Request.Context()
	organizationID := PrincipalFrom(c).OrganizationID
	maxMembers, err := effectiveMaxMembers(ctx, deps, organizationID)
	if err != nil {
		WriteInternalError(c, err, "member limit lookup")
		return
	}
	user, err := ms.AddMember(ctx, tenancy.AddMemberParams{
		OrganizationID: organizationID, TenantID: tenantID, Email: email,
		Role: tenancy.Role(roleName), MaxMembers: maxMembers,
	})
	var lim *tenancy.SeatLimitError
	switch {
	case errors.Is(err, tenancy.ErrMemberExists):
		WriteError(c, http.StatusConflict, CodeConflict, "this email is already a member of the tenant",
			FieldError{Field: "email", Message: "is already a member of this tenant"})
		return
	case errors.As(err, &lim):
		writeSeatLimit(c, lim)
		return
	case WriteLimitError(c, err):
		return
	case err != nil:
		WriteInternalError(c, err, "add member")
		return
	}

	event := newAuditEvent(c, audit.ActionTenantUserCreate)
	event.Metadata["target_user_id"] = user.ID
	event.Metadata["email"] = email
	event.Metadata["role"] = roleName
	event.TenantID = tenantID
	recordAudit(c, deps, event)
	c.JSON(http.StatusCreated, tenantUserResponse{User: user, Role: roleName})
}

// grantOrgTenantMemberWithMembers is the org-level grant on a MemberStore:
// a new member goes through AddMember (seat limit) and an existing one
// through ChangeMemberRole (last-admin guard, token revocation). The caller
// holds org_tenants:write, the organization owner's authority over every
// tenant's access, so no tenant role of theirs bounds the role granted. It
// writes the error response and returns false on failure.
func grantOrgTenantMemberWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, orgID, tenantID, email string, role tenancy.Role) (tenancy.User, tenancy.Membership, bool) {
	ctx := c.Request.Context()
	if _, ok := resolveRoleForWrite(c, deps, tenantID, string(role)); !ok {
		return tenancy.User{}, tenancy.Membership{}, false
	}

	user, err := deps.Tenancy.GetUserByEmail(ctx, orgID, email)
	if err != nil && !errors.Is(err, tenancy.ErrNotFound) {
		WriteInternalError(c, err, "user lookup")
		return tenancy.User{}, tenancy.Membership{}, false
	}
	if err == nil {
		_, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID)
		switch {
		case err == nil:
			res, err := ms.ChangeMemberRole(ctx, tenantID, user.ID, role)
			switch {
			case errors.Is(err, tenancy.ErrLastAdmin):
				writeLastAdmin(c, "demote")
				return tenancy.User{}, tenancy.Membership{}, false
			case err != nil:
				WriteInternalError(c, err, "grant membership")
				return tenancy.User{}, tenancy.Membership{}, false
			}
			return user, res.Membership, true
		case !errors.Is(err, tenancy.ErrNotFound):
			WriteInternalError(c, err, "membership lookup")
			return tenancy.User{}, tenancy.Membership{}, false
		}
	}

	maxMembers, err := effectiveMaxMembers(ctx, deps, orgID)
	if err != nil {
		WriteInternalError(c, err, "member limit lookup")
		return tenancy.User{}, tenancy.Membership{}, false
	}
	user, err = ms.AddMember(ctx, tenancy.AddMemberParams{
		OrganizationID: orgID, TenantID: tenantID, Email: email,
		Role: role, MaxMembers: maxMembers,
	})
	var lim *tenancy.SeatLimitError
	switch {
	case errors.As(err, &lim):
		writeSeatLimit(c, lim)
		return tenancy.User{}, tenancy.Membership{}, false
	case WriteLimitError(c, err):
		return tenancy.User{}, tenancy.Membership{}, false
	case err != nil:
		WriteInternalError(c, err, "grant membership")
		return tenancy.User{}, tenancy.Membership{}, false
	}
	membership, err := deps.Tenancy.GetMembership(ctx, user.ID, tenantID)
	if err != nil {
		WriteInternalError(c, err, "membership lookup")
		return tenancy.User{}, tenancy.Membership{}, false
	}
	return user, membership, true
}

// splitQueryList reads a repeatable and/or comma-separated query
// parameter, dropping empties and duplicates.
func splitQueryList(c *gin.Context, name string) []string {
	var out []string
	for _, raw := range c.QueryArray(name) {
		for _, v := range strings.Split(raw, ",") {
			v = strings.TrimSpace(v)
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// maxMemberQueryLen bounds the list's q parameter.
const maxMemberQueryLen = 200

// parseMemberFilter reads and validates the members list parameters,
// writing the 422 itself.
func parseMemberFilter(c *gin.Context, deps Deps, tenantID string) (tenancy.MemberListFilter, bool) {
	invalid := func(field, msg string) (tenancy.MemberListFilter, bool) {
		WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, field+" "+msg, FieldError{Field: field, Message: msg})
		return tenancy.MemberListFilter{}, false
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	f := tenancy.MemberListFilter{
		Cursor: c.Query("cursor"), Limit: limit,
		All: c.Query("limit") == "" && c.Query("cursor") == "",
		Q:   strings.TrimSpace(c.Query("q")),
	}
	if len(f.Q) > maxMemberQueryLen {
		return invalid("q", "must be at most "+strconv.Itoa(maxMemberQueryLen)+" characters")
	}
	for _, r := range splitQueryList(c, "role") {
		if _, ok := ValidateRoleName(c.Request.Context(), deps.RBAC, tenantID, r); !ok {
			return invalid("role", RoleValidationFieldMessage)
		}
		f.Roles = append(f.Roles, r)
	}
	for _, a := range splitQueryList(c, "activity") {
		if !slices.Contains(tenancy.MemberActivities, a) {
			return invalid("activity", "must be one of: "+strings.Join(tenancy.MemberActivities, ", "))
		}
		f.Activity = append(f.Activity, a)
	}
	if s := c.Query("sort"); s != "" {
		if !slices.Contains(tenancy.MemberSorts, s) {
			return invalid("sort", "must be one of: "+strings.Join(tenancy.MemberSorts, ", "))
		}
		f.Sort = s
	}
	if d := c.Query("dir"); d != "" {
		if d != tenancy.SortAsc && d != tenancy.SortDesc {
			return invalid("dir", "must be asc or desc")
		}
		f.Dir = d
	}
	return f, true
}

// userListMeta is paginationMeta plus the filtered total.
type userListMeta struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	// Total counts every member matching the filters, whatever the page.
	Total int `json:"total"`
} //@name UserListMeta

func memberResponse(m tenancy.Member, withSessions bool) tenantUserResponse {
	tokens := m.TokenCount
	resp := tenantUserResponse{
		User:          m.User,
		Role:          string(m.Role),
		LastActiveAt:  m.LastActiveAt,
		Status:        m.Status,
		LastLoginAt:   m.LastLoginAt,
		TokenCount:    &tokens,
		AuthProviders: m.AuthProviders,
		DisplayName:   m.DisplayName,
		Login:         m.Login,
	}
	if withSessions {
		n := m.SessionCount
		resp.SessionCount = &n
	}
	return resp
}

// listTenantUsersWithMembers is listTenantUsersHandler on a MemberStore.
func listTenantUsersWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, tenantID string) {
	filter, ok := parseMemberFilter(c, deps, tenantID)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	page, err := ms.ListMembers(ctx, tenantID, filter)
	if errors.Is(err, pagination.ErrInvalidCursor) {
		WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid cursor")
		return
	}
	if err != nil {
		WriteInternalError(c, err, "list users")
		return
	}

	// Sessions kept outside the Postgres table (Valkey) are invisible to
	// the list's SQL: overlay their last activity for the page's members
	// (ordering and filtering still use the table's figures) and leave
	// session_count out, since counting them is a per-user lookup.
	tableSessions := deps.Sessions != nil && session.InTable(deps.Sessions)
	var lastSeen map[string]time.Time
	if deps.Sessions != nil && !tableSessions && len(page.Records) > 0 {
		ids := make([]string, len(page.Records))
		for i, m := range page.Records {
			ids[i] = m.ID
		}
		if lastSeen, err = deps.Sessions.LastSeenForUsers(ctx, tenantID, ids); err != nil {
			WriteInternalError(c, err, "last-seen lookup")
			return
		}
	}

	out := make([]tenantUserResponse, len(page.Records))
	for i, m := range page.Records {
		if seen, ok := lastSeen[m.ID]; ok && (m.LastActiveAt == nil || seen.After(*m.LastActiveAt)) {
			m.LastActiveAt = &seen
			if m.Status == tenancy.MemberStatusPending {
				m.Status = tenancy.MemberStatusActive
			}
		}
		out[i] = memberResponse(m, tableSessions)
	}
	if err := markSSOGranted(ctx, deps, tenantID, out); err != nil {
		WriteInternalError(c, err, "sso grant lookup")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": out,
		"meta": userListMeta{NextCursor: page.NextCursor, HasMore: page.HasMore, Total: page.Total},
	})
}

func writeLastAdmin(c *gin.Context, action string) {
	WriteError(c, http.StatusConflict, CodeConflict,
		"cannot "+action+" the last admin: the tenant would be left without an admin",
		FieldError{Field: "user_id", Message: "is the only holder of the admin role in this tenant"})
}

// putTenantUserRoleWithMembers is putTenantUserRoleHandler on a MemberStore.
func putTenantUserRoleWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, tenantID string) {
	var req putTenantUserRoleRequest
	if !BindJSON(c, &req) {
		return
	}
	role, ok := resolveRoleForWrite(c, deps, tenantID, req.Role)
	if !ok {
		return
	}

	ctx := c.Request.Context()
	userID := c.Param("user_id")
	if !validUUID(userID) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	}
	current, err := deps.Tenancy.GetMembership(ctx, userID, tenantID)
	if errors.Is(err, tenancy.ErrNotFound) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	}
	if err != nil {
		WriteInternalError(c, err, "membership lookup")
		return
	}
	if refuseEscalation(c, deps, role.ID, escalationGrantMessage) ||
		refuseEscalation(c, deps, current.RoleID, escalationModifyMessage) {
		return
	}

	res, err := ms.ChangeMemberRole(ctx, tenantID, userID, tenancy.Role(req.Role))
	switch {
	case errors.Is(err, tenancy.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	case errors.Is(err, tenancy.ErrLastAdmin):
		writeLastAdmin(c, "demote")
		return
	case err != nil:
		WriteInternalError(c, err, "set user role")
		return
	}

	if res.InvitesRevoked > 0 {
		slog.InfoContext(ctx, "withdrew pending invites beyond the member's new role",
			"tenant_id", tenantID, "target_user", userID, "invites_revoked", res.InvitesRevoked)
	}

	event := newAuditEvent(c, audit.ActionTenantUserRoleUpdate)
	event.TenantID = tenantID
	event.Metadata["target_user_id"] = userID
	event.Metadata["tokens_revoked"] = res.TokensRevoked
	ch := audit.Changes{}
	ch.Set("role", string(res.PreviousRole), req.Role)
	event.Metadata = ch.Apply(event.Metadata)
	recordAudit(c, deps, event)
	c.JSON(http.StatusOK, res.Membership)
}

// removeTenantUserWithMembers is removeTenantUserHandler on a MemberStore:
// the removal revokes the member's sessions and tokens in this tenant.
func removeTenantUserWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, tenantID string) {
	userID := c.Param("user_id")
	if userID == PrincipalFrom(c).UserID {
		WriteError(c, http.StatusForbidden, CodeForbidden, "can't remove your own account")
		return
	}
	ctx := c.Request.Context()
	if !validUUID(userID) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	}
	current, err := deps.Tenancy.GetMembership(ctx, userID, tenantID)
	if errors.Is(err, tenancy.ErrNotFound) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	}
	if err != nil {
		WriteInternalError(c, err, "membership lookup")
		return
	}
	if refuseEscalation(c, deps, current.RoleID, escalationModifyMessage) {
		return
	}

	// Sessions outside the Postgres table are revoked after the
	// transaction; count them first so the audit event can say how many.
	outside := 0
	if deps.Sessions != nil && !session.InTable(deps.Sessions) {
		if sessions, err := deps.Sessions.ListSessionsForUser(ctx, userID); err == nil {
			for _, s := range sessions {
				if s.TenantID == tenantID {
					outside++
				}
			}
		}
	}

	res, err := ms.RemoveMember(ctx, tenantID, userID)
	switch {
	case errors.Is(err, tenancy.ErrNotFound):
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return
	case errors.Is(err, tenancy.ErrLastAdmin):
		writeLastAdmin(c, "remove")
		return
	case err != nil:
		WriteInternalError(c, err, "remove member")
		return
	}
	if deps.Sessions != nil {
		// Idempotent; ends sessions the table does not hold. The removed
		// membership already invalidates them on their next request.
		if err := deps.Sessions.RevokeAllForUserInTenant(ctx, userID, tenantID); err != nil {
			slog.WarnContext(ctx, "revoke removed member's sessions failed", "err", err)
		}
		res.SessionsRevoked += outside
	}

	if res.InvitesRevoked > 0 {
		slog.InfoContext(ctx, "withdrew pending invites of the removed member",
			"tenant_id", tenantID, "target_user", userID, "invites_revoked", res.InvitesRevoked)
	}

	event := newAuditEvent(c, audit.ActionTenantUserRemove)
	event.TenantID = tenantID
	event.Metadata["target_user_id"] = userID
	event.Metadata["sessions_revoked"] = res.SessionsRevoked
	event.Metadata["tokens_revoked"] = res.TokensRevoked
	recordAudit(c, deps, event)
	c.AbortWithStatus(http.StatusNoContent)
}

// createInviteWithMembers is createInviteHandler's write on a MemberStore:
// the role may not exceed the caller's and a live invite takes a seat.
func createInviteWithMembers(c *gin.Context, deps Deps, ms tenancy.MemberStore, tenantID, githubLogin, githubUserID, roleName string) {
	role, ok := resolveRoleForWrite(c, deps, tenantID, roleName)
	if !ok {
		return
	}
	if refuseEscalation(c, deps, role.ID, escalationGrantMessage) {
		return
	}
	ctx := c.Request.Context()
	principal := PrincipalFrom(c)
	maxMembers, err := effectiveMaxMembers(ctx, deps, principal.OrganizationID)
	if err != nil {
		WriteInternalError(c, err, "member limit lookup")
		return
	}
	invite, err := ms.CreateInviteWithinLimit(ctx, principal.OrganizationID, tenantID, githubLogin, tenancy.Role(roleName), principal.UserID, maxMembers, tenancy.WithGitHubUserID(githubUserID))
	var lim *tenancy.SeatLimitError
	switch {
	case errors.Is(err, tenancy.ErrInviteAlreadyPending):
		WriteError(c, http.StatusConflict, CodeConflict, "this tenant already has a pending invite for this github login")
		return
	case errors.As(err, &lim):
		writeSeatLimit(c, lim)
		return
	case WriteLimitError(c, err):
		return
	case err != nil:
		WriteInternalError(c, err, "create invite")
		return
	}
	if principal.UserID != "" {
		if u, err := deps.Tenancy.GetUser(ctx, principal.UserID); err == nil {
			invite.InvitedByEmail = u.Email
		}
	}

	event := newAuditEvent(c, audit.ActionTenantInviteCreate)
	event.TenantID = tenantID
	event.Metadata["invite_id"] = invite.ID
	event.Metadata["github_login"] = githubLogin
	event.Metadata["role"] = roleName
	recordAudit(c, deps, event)
	c.JSON(http.StatusCreated, invite)
}

// memberSessionResponse is one live session of a member in this tenant.
// ip is only included for callers who may revoke sessions or write users.
type memberSessionResponse struct {
	ID               string    `json:"id"`
	CreatedAt        time.Time `json:"created_at"`
	LastSeenAt       time.Time `json:"last_seen_at"`
	UserAgent        string    `json:"user_agent"`
	UserAgentSummary string    `json:"user_agent_summary,omitempty"`
	IP               string    `json:"ip,omitempty"`
	IsCurrent        bool      `json:"is_current"`
} //@name MemberSession

// tenantSessionsOf lists userID's live sessions in tenantID. ok is false
// (response already written) when the user is not a member of the tenant.
func tenantSessionsOf(c *gin.Context, deps Deps, tenantID, userID string) ([]session.Session, bool) {
	ctx := c.Request.Context()
	if !validUUID(userID) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return nil, false
	}
	if _, err := deps.Tenancy.GetMembership(ctx, userID, tenantID); errors.Is(err, tenancy.ErrNotFound) {
		WriteError(c, http.StatusNotFound, CodeNotFound, "user not found")
		return nil, false
	} else if err != nil {
		WriteInternalError(c, err, "membership lookup")
		return nil, false
	}
	all, err := deps.Sessions.ListSessionsForUser(ctx, userID)
	if err != nil {
		WriteInternalError(c, err, "list user sessions")
		return nil, false
	}
	var out []session.Session
	for _, s := range all {
		if s.TenantID == tenantID {
			out = append(out, s)
		}
	}
	return out, true
}

// listTenantUserSessionsHandler lists a member's live sessions in the
// tenant, so an admin can see where they are signed in before ending one.
//
// @Summary		List a member's active sessions
// @Description	Requires the `users:read` permission on `tenant_id`. Live browser sessions the
// @Description	member holds in this tenant, most recently active first. `ip` is only included
// @Description	for callers holding `sessions:revoke` or `users:write`. Registered only when the
// @Description	deployment keeps browser sessions. 404 for a user who is not a member of this
// @Description	tenant.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			user_id		path	string	true	"User ID"
// @Success		200	{object}	object{data=[]memberSessionResponse}
// @Failure		404	{object}	ErrorEnvelope	"not_found: `user_id` not found, or not in this tenant"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id}/sessions [get]
func listTenantUserSessionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		sessions, ok := tenantSessionsOf(c, deps, tenantID, c.Param("user_id"))
		if !ok {
			return
		}
		principal := PrincipalFrom(c)
		showIP := HasPermission(principal, rbac.PermissionSessionsRevoke) || HasPermission(principal, rbac.PermissionUsersWrite)
		out := make([]memberSessionResponse, len(sessions))
		for i, s := range sessions {
			out[i] = memberSessionResponse{
				ID:               s.ID,
				CreatedAt:        s.CreatedAt,
				LastSeenAt:       s.LastSeenAt,
				UserAgent:        s.UserAgent,
				UserAgentSummary: summarizeUserAgent(s.UserAgent),
				IsCurrent:        principal.SessionID != "" && s.ID == principal.SessionID,
			}
			if showIP {
				out[i].IP = s.IP
			}
		}
		c.JSON(http.StatusOK, gin.H{"data": out})
	}
}

// revokeTenantUserSessionHandler ends one of a member's sessions in the
// tenant.
//
// @Summary		Revoke one of a user's sessions
// @Description	Requires the `sessions:revoke` permission on `tenant_id`. Ends one live browser
// @Description	session of the member in this tenant; API tokens are untouched. Registered only
// @Description	when the deployment keeps browser sessions. 404 for an unknown session, a user
// @Description	who is not a member of this tenant, or a session belonging to another tenant.
// @Tags			users
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Param			user_id		path	string	true	"User ID"
// @Param			session_id	path	string	true	"Session ID"
// @Success		204	"no body"
// @Failure		404	{object}	ErrorEnvelope	"not_found"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/users/{user_id}/sessions/{session_id} [delete]
func revokeTenantUserSessionHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		userID := c.Param("user_id")
		sessions, ok := tenantSessionsOf(c, deps, tenantID, userID)
		if !ok {
			return
		}
		sessionID := c.Param("session_id")
		if !slices.ContainsFunc(sessions, func(s session.Session) bool { return s.ID == sessionID }) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "session not found")
			return
		}
		if err := deps.Sessions.RevokeByID(c.Request.Context(), sessionID); err != nil {
			WriteInternalError(c, err, "revoke user session")
			return
		}

		event := newAuditEvent(c, audit.ActionSessionRevoke)
		event.TenantID = tenantID
		event.Metadata["target_user_id"] = userID
		event.Metadata["session_id"] = sessionID
		recordAudit(c, deps, event)
		c.AbortWithStatus(http.StatusNoContent)
	}
}

// summarizeUserAgent reduces a User-Agent header to "Browser on OS", empty
// when neither is recognised.
func summarizeUserAgent(ua string) string {
	if ua == "" {
		return ""
	}
	browser := ""
	// Order matters: Edge and Opera also say Chrome, Chrome also says Safari.
	for _, b := range []struct{ token, name string }{
		{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"},
		{"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"},
	} {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	osName := ""
	for _, o := range []struct{ token, name string }{
		{"iPhone", "iOS"}, {"iPad", "iOS"}, {"Android", "Android"},
		{"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"CrOS", "ChromeOS"}, {"Linux", "Linux"},
	} {
		if strings.Contains(ua, o.token) {
			osName = o.name
			break
		}
	}
	switch {
	case browser != "" && osName != "":
		return browser + " on " + osName
	case browser != "":
		return browser
	default:
		return osName
	}
}
