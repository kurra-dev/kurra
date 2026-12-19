// onboarding.go implements the two sign-in branches provision (in
// githubauth.go) defers instead of resolving silently — see
// ErrOnboardingRequired and ErrSelectOrganizationRequired's docs.
// Both branches follow the same signed-token shape
// internal/api/terraform_oauth.go's authorization code uses (HMAC'd,
// expiring, single-use, opaque) for the same reason: the browser is
// mid-flow with no session yet, so there's nothing else to check a
// request against.
//
// The HTTP-facing endpoints that consume these tokens live in
// internal/api (github_onboarding.go), not here — internal/api already
// imports this package (Deps.GitHubAuth), so the reverse import would
// cycle. This file only exports what those handlers need: the token
// types, their sign/parse/consume functions, and the two provisioning
// methods below.
package githubauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/oauthcode"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var (
	// ErrTokenUsed is returned when an onboarding or select-organization
	// token was already redeemed.
	ErrTokenUsed = errors.New("githubauth: token has already been used")
	// ErrTokenStoreUnavailable is returned when single-use cannot be
	// enforced: no store configured, or the store failed. The token is
	// refused; it is a server fault, not a bad token.
	ErrTokenStoreUnavailable = errors.New("githubauth: single-use store unavailable")
)

// onboardingTokenTTL bounds how long an onboarding/select-organization
// link stays usable — generous relative to a real IdP redirect (which
// happens in milliseconds) because a human has to read a screen and
// type an organization name in between, same reasoning as
// terraformOAuthCodeTTL.
const onboardingTokenTTL = 15 * time.Minute

// OnboardingToken carries a resolved-but-not-yet-provisioned GitHub
// identity from CallbackHandler (or, with IsAdditionalOrganization set,
// an already-signed-in-elsewhere identity choosing "+ Create a new
// organization" from the select-organization screen) to
// CompleteOnboarding. Subject/Email/Login/Name/AvatarURL are always
// populated, in both cases: CompleteOnboarding always creates a brand
// new, organization-scoped User + Identity for t.Subject/t.Email,
// regardless of whether that subject already has Identity rows in other
// organizations (see tenancy.User's doc — a User is never shared across
// organizations, so there is no existing user_id to reuse here).
type OnboardingToken struct {
	Subject   string
	Email     string
	Login     string
	Name      string
	AvatarURL string
	// IsAdditionalOrganization is false for a brand-new GitHub identity
	// (the zero-org case) and true when this token instead represents
	// "add another organization" for someone who already has at least
	// one elsewhere — audit-wording/display only (see
	// CompleteOnboarding and githubOnboardingInfoHandler's
	// has_existing_membership field), not a user_id to reuse.
	IsAdditionalOrganization bool
	// NotAfter, when set, is the absolute expiry of the session the token
	// was minted from: the session redeeming it creates ends no later, so a
	// new organization cannot restart a sign-in's lifetime. Zero for a token
	// minted at GitHub sign-in.
	NotAfter time.Time
	// AuthTime, when set, is the originating sign-in time of the session the
	// token was minted from (createMyOrganizationOnboardingTokenHandler's
	// "add an organization" case): the session redeeming it inherits this
	// lineage, so the new org's session is no newer than the one it came
	// from and cannot pivot cross-org to an identity minted at redemption.
	// Also set to the GitHub sign-in's time for a token exchanged for a
	// select-organization token. Zero for a token minted at a genuine fresh
	// GitHub sign-in.
	AuthTime time.Time
	// RootUserID, set when a session minted the token, is the user whose
	// sign-in that session descends from; the session redeeming the token is derived from
	// that user, so revoking them ends it. Empty for a fresh sign-in.
	RootUserID string
	ExpiresAt  time.Time
	Nonce      string
}

// SelectOrganizationToken carries a returning GitHub identity that has
// Identity rows in more than one organization (see Identity's doc) from
// CallbackHandler to the select-organization screen's endpoints. Carries
// no user_id: which of the subject's several organization-scoped Users
// applies isn't known until an organization is chosen — see
// CompleteSelectOrganization.
type SelectOrganizationToken struct {
	Subject   string
	Email     string
	Login     string
	Name      string
	AvatarURL string
	// IssuedAt is the signed time of the GitHub sign-in that produced the
	// token; the session it redeems into takes it as its auth_time. Zero
	// for a token minted without one.
	IssuedAt  time.Time
	ExpiresAt time.Time
	Nonce     string
}

// CompleteOnboarding is OnboardingToken's redemption: creates a brand
// new Organization + Tenant + User + Membership from operator-typed
// orgName/tenantName rather than a profile-derived one — the interactive
// replacement for the old provisionNewOrganization, which silently
// auto-created both names on every self-signup. Always creates a new,
// organization-scoped User for t.Email, regardless of
// t.IsAdditionalOrganization (see that field's doc and tenancy.User's
// doc — one GitHub subject fans out into N distinct Users, one per
// organization, never sharing a user_id across them); also creates the
// paired Identity for t.Subject, unless t.Subject is empty (the "add an
// organization from an already-authenticated session with no GitHub
// identity on file" case — see createMyOrganizationOnboardingTokenHandler).
// Signs the new user into the new tenant on success.
//
// The organization, tenant, user, the user's tenant admin membership and
// their organization owner membership are created in one transaction
// (tenancy.OrganizationProvisioner), so the creator owns what they
// created from the first moment it exists.
func (h *Handler) CompleteOnboarding(ctx context.Context, t OnboardingToken, orgName, tenantName string) (userID, tenantID string, err error) {
	if !h.Config.AllowSignup {
		return "", "", ErrSignupDisabled
	}
	if t.Email == "" {
		return "", "", ErrEmailRequired
	}
	provisioner, ok := h.Tenancy.(tenancy.OrganizationProvisioner)
	if !ok {
		return "", "", errors.New("githubauth: tenancy store cannot provision organizations")
	}
	var maxDeploymentTenants int
	if h.MaxDeploymentTenants != nil {
		if maxDeploymentTenants, err = h.MaxDeploymentTenants(ctx); err != nil {
			return "", "", fmt.Errorf("deployment tenant limit: %w", err)
		}
	}
	created, err := provisioner.ProvisionOrganization(ctx, tenancy.NewOrganization{
		Name:                 orgName,
		TenantName:           tenantName,
		TenantSlug:           tenancy.DeriveSlug(t.Login),
		OwnerEmail:           t.Email,
		MaxDeploymentTenants: maxDeploymentTenants,
	})
	if err != nil {
		return "", "", err
	}
	organization, tenant, user := created.Organization, created.Tenant, created.Owner
	if h.SeedRegistries != nil {
		h.SeedRegistries(ctx, tenant.ID)
	}
	if t.Subject != "" {
		// Empty for createMyOrganizationOnboardingTokenHandler's "add an
		// organization from an already-authenticated session" case when
		// that session has no GitHub identity on file at all (an
		// SSO-only or token-provisioned account) — nothing to link.
		if _, err := h.Store.CreateIdentity(ctx, t.Subject, user.ID, organization.ID, Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}); err != nil {
			return "", "", fmt.Errorf("create identity: %w", err)
		}
	}

	if h.Audit != nil {
		if err := h.Audit.Record(ctx, audit.Event{
			Actor:    user.ID,
			Action:   audit.ActionOrganizationSelfSignup,
			TenantID: tenant.ID,
			Metadata: map[string]any{
				"organization_id":         organization.ID,
				"organization_name":       organization.Name,
				"tenant_name":             tenant.Name,
				"github_login":            t.Login,
				"additional_organization": t.IsAdditionalOrganization,
			},
		}); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return user.ID, tenant.ID, nil
}

// ErrInviteNotFound is returned by AcceptInvite when the token's login
// has no live invite matching the one named.
var ErrInviteNotFound = errors.New("githubauth: no matching pending invite")

// PendingInvite returns the live invite for t's GitHub login and the
// tenant it targets, for display on the onboarding screen. ok is false
// when there is none, or for an identity that already has an account
// (an additional-organization token): joining an invite is only offered
// to a brand-new identity.
func (h *Handler) PendingInvite(ctx context.Context, t OnboardingToken) (invite tenancy.Invite, tenant tenancy.Tenant, ok bool) {
	if t.IsAdditionalOrganization || t.Login == "" || t.Subject == "" {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	invites, err := h.invitesFor(ctx, t.Login, t.Subject)
	if err != nil || len(invites) == 0 {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	invite = invites[0]
	tenant, err = h.Tenancy.GetTenant(ctx, invite.TenantID)
	if err != nil {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	return invite, tenant, true
}

// ErrGitHubUserNotFound is returned by ResolveUserID when no GitHub account
// has the login.
var ErrGitHubUserNotFound = errors.New("githubauth: no GitHub account has that login")

// githubLoginPattern is what GitHub allows as a login: letters, digits and
// single hyphens, up to 39 characters. Checked before the login is put into a
// URL.
var githubLoginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9]|-[A-Za-z0-9]){0,38}$`)

// ResolveUserID returns GitHub's numeric id of the account that has login now:
// the identity an invite for that login is bound to. ErrGitHubUserNotFound if
// there is no such account; any other error means GitHub could not say. It
// asks as the OAuth app, which lifts the rate limit well above an anonymous
// caller's.
func (h *Handler) ResolveUserID(ctx context.Context, login string) (id string, err error) {
	if !githubLoginPattern.MatchString(login) {
		return "", ErrGitHubUserNotFound
	}
	ctx, span := h.tracer().Start(ctx, "githubauth.resolve_user")
	defer func() {
		if err != nil && !errors.Is(err, ErrGitHubUserNotFound) {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/users/"+login, nil)
	if err != nil {
		return "", err
	}
	if h.Config.ClientID != "" && h.Config.ClientSecret != "" {
		req.SetBasicAuth(h.Config.ClientID, h.Config.ClientSecret)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "kurra")
	resp, err := h.client().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", ErrGitHubUserNotFound
	default:
		return "", fmt.Errorf("github users lookup: unexpected status %d", resp.StatusCode)
	}
	var user githubUser
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&user); err != nil {
		return "", err
	}
	if user.ID == 0 {
		return "", errors.New("github user response had no id")
	}
	return strconv.FormatInt(user.ID, 10), nil
}

// invitesFor returns the live invites addressed to login that were made for
// the GitHub account with the numeric id subject, oldest first. A login names
// whoever holds it now; the id names who held it when the invite was made, and
// only that account may take the invite. An invite that recorded no id
// (made before it was) is offered to no one.
func (h *Handler) invitesFor(ctx context.Context, login, subject string) ([]tenancy.Invite, error) {
	var candidates []tenancy.Invite
	if lister, ok := h.Tenancy.(tenancy.PendingInviteLister); ok {
		all, err := lister.ListPendingInvitesByLogin(ctx, login)
		if err != nil {
			return nil, err
		}
		candidates = all
	} else {
		invite, err := h.Tenancy.FindPendingInviteByLogin(ctx, login)
		switch {
		case errors.Is(err, tenancy.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			candidates = []tenancy.Invite{invite}
		}
	}
	var out []tenancy.Invite
	for _, invite := range candidates {
		if invite.GitHubUserID != "" && invite.GitHubUserID == subject {
			out = append(out, invite)
		}
	}
	return out, nil
}

// AcceptInvite is the explicit acceptance of the pending invite
// inviteID by the identity in t: the invite must still be live and be
// the one PendingInvite offers t's login. Provisions the user into the
// invite's tenant and consumes it; the caller signs the returned user in.
func (h *Handler) AcceptInvite(ctx context.Context, t OnboardingToken, inviteID string) (userID, tenantID string, err error) {
	invite, _, ok := h.PendingInvite(ctx, t)
	if !ok || inviteID == "" || invite.ID != inviteID {
		return "", "", ErrInviteNotFound
	}
	return h.provisionFromInvite(ctx, t.Subject, t.Email, Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}, invite)
}

// UserInvite is a live invite addressed to a signed-in member's GitHub
// login, with the names a screen needs to show it.
type UserInvite struct {
	Invite           tenancy.Invite
	Tenant           tenancy.Tenant
	OrganizationName string
}

// InvitesForUser lists the live invites addressed to userID's GitHub login
// (from its linked identity) for tenants the user is not already in.
// Empty for a user with no GitHub identity, or a store that cannot list
// invites by login.
func (h *Handler) InvitesForUser(ctx context.Context, userID string) ([]UserInvite, error) {
	_, _, offers, err := h.userInvites(ctx, userID)
	return offers, err
}

func (h *Handler) userInvites(ctx context.Context, userID string) (tenancy.User, Identity, []UserInvite, error) {
	identity, err := h.Store.GetIdentityByUserID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return tenancy.User{}, Identity{}, nil, nil
	}
	if err != nil {
		return tenancy.User{}, Identity{}, nil, err
	}
	if identity.ExternalLogin == "" || identity.ExternalSubject == "" {
		return tenancy.User{}, identity, nil, nil
	}
	user, err := h.Tenancy.GetUser(ctx, userID)
	if err != nil {
		return tenancy.User{}, identity, nil, err
	}
	invites, err := h.invitesFor(ctx, identity.ExternalLogin, identity.ExternalSubject)
	if err != nil {
		return tenancy.User{}, identity, nil, err
	}
	var offers []UserInvite
	for _, invite := range invites {
		tenant, err := h.Tenancy.GetTenant(ctx, invite.TenantID)
		if errors.Is(err, tenancy.ErrNotFound) {
			continue
		}
		if err != nil {
			return tenancy.User{}, identity, nil, err
		}
		member, err := h.isMember(ctx, user, tenant)
		if err != nil {
			return tenancy.User{}, identity, nil, err
		}
		if member {
			continue
		}
		organization, err := h.Org.GetOrganization(ctx, tenant.OrganizationID)
		if err != nil {
			return tenancy.User{}, identity, nil, err
		}
		offers = append(offers, UserInvite{Invite: invite, Tenant: tenant, OrganizationName: organization.Name})
	}
	return user, identity, offers, nil
}

// isMember reports whether user's email already has a membership in
// tenant, in user's own organization or another one.
func (h *Handler) isMember(ctx context.Context, user tenancy.User, tenant tenancy.Tenant) (bool, error) {
	target := user
	if tenant.OrganizationID != user.OrganizationID {
		var err error
		target, err = h.Tenancy.GetUserByEmail(ctx, tenant.OrganizationID, user.Email)
		if errors.Is(err, tenancy.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	_, err := h.Tenancy.GetMembership(ctx, target.ID, tenant.ID)
	if errors.Is(err, tenancy.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// AcceptInviteForUser joins the signed-in userID to inviteID's tenant: the
// invite must be one InvitesForUser offers. Another organization gets its
// own user for the member's email, linked to the same GitHub identity,
// like a sign-in-time invite. The session is left alone; switching into
// the tenant is the existing switch-tenant call.
func (h *Handler) AcceptInviteForUser(ctx context.Context, userID, inviteID string) (accepted UserInvite, err error) {
	user, identity, offers, err := h.userInvites(ctx, userID)
	if err != nil {
		return UserInvite{}, err
	}
	var offer UserInvite
	for _, o := range offers {
		if o.Invite.ID == inviteID {
			offer = o
			break
		}
	}
	if offer.Invite.ID == "" {
		return UserInvite{}, ErrInviteNotFound
	}
	// Reached with a GitHub identity, so the email is a verified one.
	if user.Email == "" {
		return UserInvite{}, ErrEmailRequired
	}
	if offer.Tenant.OrganizationID != user.OrganizationID {
		if err := h.refuseSSOLinkedEmail(ctx, offer.Tenant.OrganizationID, user.Email); err != nil {
			return UserInvite{}, err
		}
	}
	// Consume first: a revoked, withdrawn or expired invite, or a second
	// accept, stops here and joins no one.
	if err := h.claimInvite(ctx, offer.Invite.ID); err != nil {
		return UserInvite{}, err
	}
	defer func() {
		if err != nil {
			h.releaseInvite(ctx, offer.Invite.ID)
		}
	}()
	// A consumed invite no longer counts as a seat, so the join is.
	target, err := h.joinTenant(ctx, offer.Tenant, user.Email, offer.Invite.Role)
	if err != nil {
		return UserInvite{}, err
	}
	if target.ID != user.ID {
		identities, err := h.Store.ListIdentitiesBySubject(ctx, identity.ExternalSubject)
		if err != nil {
			return UserInvite{}, err
		}
		linked := false
		for _, existing := range identities {
			if existing.OrganizationID == offer.Tenant.OrganizationID {
				linked = true
				break
			}
		}
		if !linked {
			if err := h.endPriorAccess(ctx, target.ID); err != nil {
				return UserInvite{}, err
			}
			profile := Profile{Login: identity.ExternalLogin, Name: identity.Name, AvatarURL: identity.AvatarURL}
			if _, err := h.Store.CreateIdentity(ctx, identity.ExternalSubject, target.ID, offer.Tenant.OrganizationID, profile); err != nil {
				return UserInvite{}, err
			}
		}
	}
	return offer, nil
}

// DeclineInviteForUser deletes inviteID, one InvitesForUser offers userID,
// the way an admin's revoke does: the inviter can invite again.
func (h *Handler) DeclineInviteForUser(ctx context.Context, userID, inviteID string) (UserInvite, error) {
	_, _, offers, err := h.userInvites(ctx, userID)
	if err != nil {
		return UserInvite{}, err
	}
	for _, o := range offers {
		if o.Invite.ID != inviteID {
			continue
		}
		if err := h.Tenancy.RevokeInvite(ctx, o.Tenant.ID, o.Invite.ID); err != nil {
			if errors.Is(err, tenancy.ErrNotFound) {
				return UserInvite{}, ErrInviteNotFound
			}
			return UserInvite{}, err
		}
		return o, nil
	}
	return UserInvite{}, ErrInviteNotFound
}

// SignInAfterOnboarding creates a session for (userID, tenantID) and
// sets its cookie on c — CompleteOnboarding/CompleteSelectOrganization's
// shared final step, exported for internal/api's JSON endpoints to call
// (see createSession's doc for why signIn's own HTML-redirect shape
// doesn't fit those callers).
func (h *Handler) SignInAfterOnboarding(c *gin.Context, userID, tenantID string, profile Profile, notAfter time.Time, origin session.Origin) error {
	return h.createSession(c, userID, tenantID, profile, notAfter, origin)
}

// CompleteSelectOrganization resolves which of t.Subject's several
// organization-scoped Identities/Users belongs to organizationID (never
// trusting a client-supplied user_id — t.Subject came off the signed
// token, the same defense-in-depth posture as every other admin action
// that re-derives authority server-side) and, if one does, signs into
// any one live tenant that User has membership in within it. See
// tenancy.Store.ListTenantsForUserInOrg's doc for why "any one" is
// correct: multi-tenant membership within one organization is what the
// existing org/tenant switcher already covers, this step only needs to
// land somewhere real. Returns ErrNotFound if t.Subject has no Identity
// in organizationID at all.
func (h *Handler) CompleteSelectOrganization(ctx context.Context, t SelectOrganizationToken, organizationID string) (userID, tenantID string, err error) {
	identities, err := h.Store.ListIdentitiesBySubject(ctx, t.Subject)
	if err != nil {
		return "", "", fmt.Errorf("list identities: %w", err)
	}
	for _, identity := range identities {
		user, err := h.Tenancy.GetUser(ctx, identity.TenancyUserID)
		if err != nil {
			return "", "", err
		}
		if user.OrganizationID != organizationID {
			continue
		}
		tenants, err := h.Tenancy.ListTenantsForUserInOrg(ctx, user.ID, organizationID, tenancy.TenantListFilter{Limit: 1})
		if err != nil {
			return "", "", fmt.Errorf("list tenants for user in org: %w", err)
		}
		if len(tenants.Records) == 0 {
			return "", "", ErrNotFound
		}
		return user.ID, tenants.Records[0].ID, nil
	}
	return "", "", ErrNotFound
}

// SetOnboardingSigningKey sets the key that signs/verifies
// OnboardingToken and SelectOrganizationToken — call once at startup,
// domain-separated from every other signed-token key in this codebase
// (terraform's authorization codes, registry/terraform's archive URLs)
// even though all trace back to the same operator-configured secret.
// Same random-per-process-if-unset posture as those — see
// api.SetTerraformOAuthSigningKey's doc.
func SetOnboardingSigningKey(key []byte) {
	onboardingSigningKeyMu.Lock()
	defer onboardingSigningKeyMu.Unlock()
	onboardingSigningKey = key
}

var (
	onboardingSigningKeyMu sync.Mutex
	onboardingSigningKey   []byte
)

func getOnboardingSigningKey() []byte {
	onboardingSigningKeyMu.Lock()
	defer onboardingSigningKeyMu.Unlock()
	if onboardingSigningKey == nil {
		onboardingSigningKey = make([]byte, 32)
		if _, err := rand.Read(onboardingSigningKey); err != nil {
			panic("githubauth: generate onboarding signing key: " + err.Error())
		}
	}
	return onboardingSigningKey
}

// Token types are stamped into the signed payload under "typ" and required on
// parse. The onboarding token and the select-organization token share one HMAC
// key and one encoding, and the onboarding payload is a superset of the
// select-organization one, so without a type tag an onboarding token parses
// cleanly as a select-organization token (and the reverse): minting one and
// spending it as the other let a leaked low-scope API token become a full-role
// session. See the 2026-10-18 security audit Finding 1.
const (
	tokenTypeOnboarding = "onboarding"
	tokenTypeSelectOrg  = "select_org"
)

// requireTokenType fails unless vals carries the expected "typ".
func requireTokenType(vals url.Values, want string) error {
	if vals.Get("typ") != want {
		return errors.New("githubauth: token is not valid for this action")
	}
	return nil
}

func signOnboardingPayload(payload string) []byte {
	mac := hmac.New(sha256.New, getOnboardingSigningKey())
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// SignOnboardingToken encodes t as an HMAC-signed, expiring, opaque
// string — see signTerraformOAuthCode's doc for the identical
// convention this mirrors. t.Nonce is overwritten with a fresh random
// value; whatever the caller passed is ignored.
func SignOnboardingToken(t OnboardingToken) string {
	nonce := randomNonce()
	t.Nonce = nonce
	t.ExpiresAt = time.Now().Add(onboardingTokenTTL)

	isAdditional := ""
	if t.IsAdditionalOrganization {
		isAdditional = "1"
	}
	payload := url.Values{
		"typ": {tokenTypeOnboarding},
		"sub": {t.Subject},
		"em":  {t.Email},
		"lg":  {t.Login},
		"nm":  {t.Name},
		"av":  {t.AvatarURL},
		"eu":  {isAdditional},
		"x":   {strconv.FormatInt(t.ExpiresAt.Unix(), 10)},
		"n":   {t.Nonce},
	}
	if !t.NotAfter.IsZero() {
		payload.Set("na", strconv.FormatInt(t.NotAfter.Unix(), 10))
	}
	if !t.AuthTime.IsZero() {
		payload.Set("at", strconv.FormatInt(t.AuthTime.Unix(), 10))
	}
	if t.RootUserID != "" {
		payload.Set("ru", t.RootUserID)
	}
	return encodeSignedPayload(payload.Encode())
}

// parseNotAfter reads a token's optional session cutoff.
func parseNotAfter(vals url.Values) (time.Time, error) {
	return parseUnixField(vals, "na", "malformed session cutoff")
}

// parseAuthTime reads a token's optional originating sign-in time.
func parseAuthTime(vals url.Values) (time.Time, error) {
	return parseUnixField(vals, "at", "malformed auth time")
}

func parseUnixField(vals url.Values, key, malformed string) (time.Time, error) {
	raw := vals.Get(key)
	if raw == "" {
		return time.Time{}, nil
	}
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, errors.New("githubauth: " + malformed)
	}
	return time.Unix(sec, 0), nil
}

// ParseAndConsumeOnboardingToken is PeekOnboardingToken plus single-use
// enforcement against the shared store, so a token redeems once across
// every replica and restart. A token already used, a nil codes or a store
// failure is refused (ErrTokenUsed, ErrTokenStoreUnavailable).
func ParseAndConsumeOnboardingToken(ctx context.Context, codes oauthcode.Store, s string) (OnboardingToken, error) {
	t, err := PeekOnboardingToken(s)
	if err != nil {
		return OnboardingToken{}, err
	}
	if err := consumeOnce(ctx, codes, consumePurposeOnboarding, t.Nonce, t.ExpiresAt); err != nil {
		return OnboardingToken{}, err
	}
	return t, nil
}

// PeekOnboardingToken parses and validates s the same way
// ParseAndConsumeOnboardingToken does, but never marks it consumed —
// for the read-only "who is this" identity lookup the onboarding screen
// makes on load, before the operator has typed anything or clicked
// submit.
func PeekOnboardingToken(s string) (OnboardingToken, error) {
	vals, err := decodeSignedPayload(s)
	if err != nil {
		return OnboardingToken{}, err
	}
	if err := requireTokenType(vals, tokenTypeOnboarding); err != nil {
		return OnboardingToken{}, err
	}
	expiresAt, err := parseExpiry(vals)
	if err != nil {
		return OnboardingToken{}, err
	}
	notAfter, err := parseNotAfter(vals)
	if err != nil {
		return OnboardingToken{}, err
	}
	authTime, err := parseAuthTime(vals)
	if err != nil {
		return OnboardingToken{}, err
	}
	return OnboardingToken{
		Subject:                  vals.Get("sub"),
		Email:                    vals.Get("em"),
		Login:                    vals.Get("lg"),
		Name:                     vals.Get("nm"),
		AvatarURL:                vals.Get("av"),
		IsAdditionalOrganization: vals.Get("eu") != "",
		NotAfter:                 notAfter,
		AuthTime:                 authTime,
		RootUserID:               vals.Get("ru"),
		ExpiresAt:                expiresAt,
		Nonce:                    vals.Get("n"),
	}, nil
}

// SignSelectOrganizationToken mirrors SignOnboardingToken for
// SelectOrganizationToken.
func SignSelectOrganizationToken(t SelectOrganizationToken) string {
	nonce := randomNonce()
	t.Nonce = nonce
	now := time.Now()
	t.ExpiresAt = now.Add(onboardingTokenTTL)

	payload := url.Values{
		"typ": {tokenTypeSelectOrg},
		"sub": {t.Subject},
		"em":  {t.Email},
		"lg":  {t.Login},
		"nm":  {t.Name},
		"av":  {t.AvatarURL},
		"it":  {strconv.FormatInt(now.UnixMilli(), 10)},
		"x":   {strconv.FormatInt(t.ExpiresAt.Unix(), 10)},
		"n":   {t.Nonce},
	}.Encode()
	return encodeSignedPayload(payload)
}

// PeekSelectOrganizationToken parses and validates s without consuming
// it — the select-organization screen calls this once on load (to list
// organizations) and the "+ Create a new organization" action calls it
// again (to mint a fresh OnboardingToken); only actually choosing an
// organization consumes it, via ParseAndConsumeSelectOrganizationToken.
func PeekSelectOrganizationToken(s string) (SelectOrganizationToken, error) {
	vals, err := decodeSignedPayload(s)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	if err := requireTokenType(vals, tokenTypeSelectOrg); err != nil {
		return SelectOrganizationToken{}, err
	}
	expiresAt, err := parseExpiry(vals)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	issuedAt, err := parseIssuedAt(vals)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	return SelectOrganizationToken{
		Subject:   vals.Get("sub"),
		Email:     vals.Get("em"),
		Login:     vals.Get("lg"),
		Name:      vals.Get("nm"),
		AvatarURL: vals.Get("av"),
		IssuedAt:  issuedAt,
		ExpiresAt: expiresAt,
		Nonce:     vals.Get("n"),
	}, nil
}

// parseIssuedAt reads the token's signed issue time (milliseconds); absent
// means zero.
func parseIssuedAt(vals url.Values) (time.Time, error) {
	raw := vals.Get("it")
	if raw == "" {
		return time.Time{}, nil
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}, errors.New("githubauth: malformed issue time")
	}
	return time.UnixMilli(ms), nil
}

// ParseAndConsumeSelectOrganizationToken is PeekSelectOrganizationToken
// plus single-use enforcement — the actual "sign into this organization"
// action calls this, never Peek, so a token can't be replayed to sign
// in twice.
// A token already used on any replica, a nil codes or a store failure is
// refused (ErrTokenUsed, ErrTokenStoreUnavailable).
func ParseAndConsumeSelectOrganizationToken(ctx context.Context, codes oauthcode.Store, s string) (SelectOrganizationToken, error) {
	t, err := PeekSelectOrganizationToken(s)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	if err := consumeOnce(ctx, codes, consumePurposeSelectOrg, t.Nonce, t.ExpiresAt); err != nil {
		return SelectOrganizationToken{}, err
	}
	return t, nil
}

func encodeSignedPayload(payload string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(signOnboardingPayload(payload))
}

func decodeSignedPayload(s string) (url.Values, error) {
	encoded, sigPart, ok := splitOnce(s, ".")
	if !ok {
		return nil, errors.New("githubauth: malformed token")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("githubauth: decode token: %w", err)
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return nil, errors.New("githubauth: malformed token signature")
	}
	payload := string(raw)
	if !hmac.Equal(gotSig, signOnboardingPayload(payload)) {
		return nil, errors.New("githubauth: invalid token signature")
	}
	vals, err := url.ParseQuery(payload)
	if err != nil {
		return nil, errors.New("githubauth: malformed token payload")
	}
	return vals, nil
}

func parseExpiry(vals url.Values) (time.Time, error) {
	expiresAtUnix, err := strconv.ParseInt(vals.Get("x"), 10, 64)
	if err != nil {
		return time.Time{}, errors.New("githubauth: malformed token expiry")
	}
	expiresAt := time.Unix(expiresAtUnix, 0)
	if time.Now().After(expiresAt) {
		return time.Time{}, errors.New("githubauth: expired token")
	}
	return expiresAt, nil
}

func splitOnce(s, sep string) (before, after string, ok bool) {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):], true
		}
	}
	return "", "", false
}

func randomNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("githubauth: generate token nonce: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// Key prefixes keep each token type's nonces apart from one another and from
// the other users of the shared single-use store.
const (
	consumePurposeOnboarding = "github-onboarding"
	consumePurposeSelectOrg  = "github-select-org"
)

// consumeSlack keeps a store row alive past the token's own expiry so
// clock skew between this process and the store's clock cannot reopen a
// redemption window.
const consumeSlack = time.Minute

// consumeOnce records nonce under purpose in codes until just past
// expiresAt. A nil store, a nonce-less token or a store error refuses the
// token; a nonce already recorded on any replica returns ErrTokenUsed.
func consumeOnce(ctx context.Context, codes oauthcode.Store, purpose, nonce string, expiresAt time.Time) error {
	if codes == nil || nonce == "" {
		return ErrTokenStoreUnavailable
	}
	first, err := codes.Consume(ctx, purpose+":"+nonce, expiresAt.Add(consumeSlack))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrTokenStoreUnavailable, err)
	}
	if !first {
		return ErrTokenUsed
	}
	return nil
}
