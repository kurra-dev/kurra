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
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/tenancy"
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
	ExpiresAt                time.Time
	Nonce                    string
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
// No bootstrap-window mechanism (contrast enterprise/orgrbac's
// org-membership one) is needed here: AddMembership grants RoleAdmin in
// the very same request that creates the organization, and the seeded
// admin system role already carries every tenant-scoped permission the
// instant that membership row exists — there's no window where the
// organization exists but its creator can't yet act on it.
func (h *Handler) CompleteOnboarding(ctx context.Context, t OnboardingToken, orgName, tenantName string) (userID, tenantID string, err error) {
	if t.Email == "" {
		return "", "", ErrEmailRequired
	}
	slug := deriveTenantSlug(t.Login)

	organization, err := h.Org.CreateOrganization(ctx, orgName)
	if err != nil {
		return "", "", fmt.Errorf("create organization: %w", err)
	}
	tenant, err := h.Tenancy.CreateTenant(ctx, organization.ID, tenantName, slug)
	if err != nil {
		return "", "", fmt.Errorf("create tenant: %w", err)
	}
	if h.SeedRegistries != nil {
		h.SeedRegistries(ctx, tenant.ID)
	}

	user, err := h.Tenancy.CreateUser(ctx, organization.ID, t.Email)
	if err != nil {
		return "", "", fmt.Errorf("create user: %w", err)
	}
	if _, err := h.Tenancy.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		return "", "", fmt.Errorf("grant admin membership: %w", err)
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

	detail := fmt.Sprintf("organization %q created via github:%s", organization.Name, t.Login)
	if t.IsAdditionalOrganization {
		detail += " (additional organization)"
	}
	if h.Audit != nil {
		if err := h.Audit.Record(ctx, audit.Event{
			Actor:    user.ID,
			Action:   audit.ActionOrganizationSelfSignup,
			Detail:   detail,
			TenantID: tenant.ID,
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
	if t.IsAdditionalOrganization || t.Login == "" {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	invite, err := h.Tenancy.FindPendingInviteByLogin(ctx, t.Login)
	if err != nil {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	tenant, err = h.Tenancy.GetTenant(ctx, invite.TenantID)
	if err != nil {
		return tenancy.Invite{}, tenancy.Tenant{}, false
	}
	return invite, tenant, true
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
	lister, ok := h.Tenancy.(tenancy.PendingInviteLister)
	if !ok || identity.ExternalLogin == "" {
		return tenancy.User{}, identity, nil, nil
	}
	user, err := h.Tenancy.GetUser(ctx, userID)
	if err != nil {
		return tenancy.User{}, identity, nil, err
	}
	invites, err := lister.ListPendingInvitesByLogin(ctx, identity.ExternalLogin)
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
func (h *Handler) AcceptInviteForUser(ctx context.Context, userID, inviteID string) (UserInvite, error) {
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
	// The invite already holds its seat, so joining is not seat-checked.
	target, err := h.joinTenant(ctx, offer.Tenant, user.Email, offer.Invite.Role, false)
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
			profile := Profile{Login: identity.ExternalLogin, Name: identity.Name, AvatarURL: identity.AvatarURL}
			if _, err := h.Store.CreateIdentity(ctx, identity.ExternalSubject, target.ID, offer.Tenant.OrganizationID, profile); err != nil {
				return UserInvite{}, err
			}
		}
	}
	if err := h.Tenancy.ConsumeInvite(ctx, offer.Invite.ID); err != nil {
		if errors.Is(err, tenancy.ErrNotFound) {
			return UserInvite{}, ErrInviteNotFound
		}
		return UserInvite{}, err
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
func (h *Handler) SignInAfterOnboarding(c *gin.Context, userID, tenantID string, profile Profile) error {
	return h.createSession(c, userID, tenantID, profile)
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
		"sub": {t.Subject},
		"em":  {t.Email},
		"lg":  {t.Login},
		"nm":  {t.Name},
		"av":  {t.AvatarURL},
		"eu":  {isAdditional},
		"x":   {strconv.FormatInt(t.ExpiresAt.Unix(), 10)},
		"n":   {t.Nonce},
	}.Encode()
	return encodeSignedPayload(payload)
}

// ParseAndConsumeOnboardingToken reverses SignOnboardingToken, rejecting
// a missing, malformed, tampered, expired, or already-used token — see
// terraformOAuthCodeConsumed's doc for the single-use tracking this
// shares the same in-memory shape with (a separate map: this token
// authorizes creating an organization, a materially different action
// from redeeming a CLI login code, so the two are never
// cross-replayable by construction, not just by having distinct random
// nonces).
func ParseAndConsumeOnboardingToken(s string) (OnboardingToken, error) {
	vals, err := decodeSignedPayload(s)
	if err != nil {
		return OnboardingToken{}, err
	}
	expiresAt, err := parseExpiry(vals)
	if err != nil {
		return OnboardingToken{}, err
	}
	nonce := vals.Get("n")
	if consumeNonce(&onboardingConsumedMu, onboardingConsumed, nonce, expiresAt) {
		return OnboardingToken{}, errors.New("githubauth: onboarding token has already been used")
	}
	return OnboardingToken{
		Subject:                  vals.Get("sub"),
		Email:                    vals.Get("em"),
		Login:                    vals.Get("lg"),
		Name:                     vals.Get("nm"),
		AvatarURL:                vals.Get("av"),
		IsAdditionalOrganization: vals.Get("eu") != "",
		ExpiresAt:                expiresAt,
		Nonce:                    nonce,
	}, nil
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
	expiresAt, err := parseExpiry(vals)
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
		ExpiresAt:                expiresAt,
		Nonce:                    vals.Get("n"),
	}, nil
}

// SignSelectOrganizationToken mirrors SignOnboardingToken for
// SelectOrganizationToken.
func SignSelectOrganizationToken(t SelectOrganizationToken) string {
	nonce := randomNonce()
	t.Nonce = nonce
	t.ExpiresAt = time.Now().Add(onboardingTokenTTL)

	payload := url.Values{
		"sub": {t.Subject},
		"em":  {t.Email},
		"lg":  {t.Login},
		"nm":  {t.Name},
		"av":  {t.AvatarURL},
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
	expiresAt, err := parseExpiry(vals)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	return SelectOrganizationToken{
		Subject:   vals.Get("sub"),
		Email:     vals.Get("em"),
		Login:     vals.Get("lg"),
		Name:      vals.Get("nm"),
		AvatarURL: vals.Get("av"),
		ExpiresAt: expiresAt,
		Nonce:     vals.Get("n"),
	}, nil
}

// ParseAndConsumeSelectOrganizationToken is PeekSelectOrganizationToken
// plus single-use enforcement — the actual "sign into this organization"
// action calls this, never Peek, so a token can't be replayed to sign
// in twice.
func ParseAndConsumeSelectOrganizationToken(s string) (SelectOrganizationToken, error) {
	t, err := PeekSelectOrganizationToken(s)
	if err != nil {
		return SelectOrganizationToken{}, err
	}
	if consumeNonce(&selectOrgConsumedMu, selectOrgConsumed, t.Nonce, t.ExpiresAt) {
		return SelectOrganizationToken{}, errors.New("githubauth: select-organization token has already been used")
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

// onboardingConsumed/selectOrgConsumed track which tokens' nonces have
// already been redeemed — same in-memory, hand-rolled, single-instance
// posture as terraformOAuthConsumed (see its doc for the accepted HA
// gap: a second instance behind a load balancer doesn't see another
// instance's consumed set, so a token could in principle be replayed
// once per instance within its TTL — low severity here too, since
// replay only re-runs an action already authorized for this exact
// identity).
var (
	onboardingConsumedMu sync.Mutex
	onboardingConsumed   = map[string]time.Time{}

	selectOrgConsumedMu sync.Mutex
	selectOrgConsumed   = map[string]time.Time{}
)

// consumeNonce reports whether nonce was already present in consumed
// (and, as a side effect, records it if not) — shared by both token
// types above. Also sweeps expired entries on every call, same as
// terraformOAuthCodeConsumed.
func consumeNonce(mu *sync.Mutex, consumed map[string]time.Time, nonce string, expiresAt time.Time) bool {
	mu.Lock()
	defer mu.Unlock()

	now := time.Now()
	for n, exp := range consumed {
		if now.After(exp) {
			delete(consumed, n)
		}
	}

	if _, seen := consumed[nonce]; seen {
		return true
	}
	consumed[nonce] = expiresAt
	return false
}
