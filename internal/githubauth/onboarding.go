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
// identity from CallbackHandler (or, with ExistingUserID set, an
// already-signed-in-elsewhere identity choosing "+ Create a new
// organization" from the select-organization screen) to
// CompleteOnboarding. Subject/Email/Login/Name/AvatarURL are always
// populated — even for the ExistingUserID case, since fetchIdentity
// already resolved them earlier in the same callback and
// CompleteOnboarding needs Subject+Email to create the Identity+User
// pair in the brand-new-signup case.
type OnboardingToken struct {
	Subject   string
	Email     string
	Login     string
	Name      string
	AvatarURL string
	// ExistingUserID is empty for a brand-new GitHub identity (the
	// zero-org case) and set to that identity's already-existing
	// tenancy.User.ID when this token instead represents "add another
	// organization" for someone who already has at least one — see
	// CompleteOnboarding.
	ExistingUserID string
	ExpiresAt      time.Time
	Nonce          string
}

// SelectOrganizationToken carries a returning GitHub identity that
// belongs to more than one organization from CallbackHandler to the
// select-organization screen's endpoints.
type SelectOrganizationToken struct {
	UserID    string
	Subject   string
	Email     string
	Login     string
	Name      string
	AvatarURL string
	ExpiresAt time.Time
	Nonce     string
}

// CompleteOnboarding is OnboardingToken's redemption: creates a brand
// new Organization + Tenant (+ User + Membership + Identity, unless
// t.ExistingUserID is already set — see that field's doc) from
// operator-typed orgName/tenantName rather than a profile-derived one —
// the interactive replacement for the old provisionNewOrganization,
// which silently auto-created both names on every self-signup. Signs
// the resulting (or existing) user into the new tenant on success.
//
// No bootstrap-window mechanism (contrast enterprise/orgrbac's
// org-membership one) is needed here: AddMembership grants RoleAdmin in
// the very same request that creates the organization, and the seeded
// admin system role already carries every tenant-scoped permission the
// instant that membership row exists — there's no window where the
// organization exists but its creator can't yet act on it.
func (h *Handler) CompleteOnboarding(ctx context.Context, t OnboardingToken, orgName, tenantName string) (userID, tenantID string, err error) {
	slug := deriveOrgSlug(t.Login)

	organization, err := h.Org.CreateOrganization(ctx, orgName, slug)
	if err != nil {
		return "", "", fmt.Errorf("create organization: %w", err)
	}
	tenant, err := h.Tenancy.CreateTenant(ctx, organization.ID, tenantName, slug)
	if err != nil {
		return "", "", fmt.Errorf("create tenant: %w", err)
	}

	if t.ExistingUserID != "" {
		// "+ Create a new organization" from select-organization: the
		// identity already has a tenancy.User (and Identity) elsewhere —
		// only grant it access to the new tenant, don't create a second
		// User/Identity for the same GitHub subject (Identity is keyed
		// 1:1 by subject; CreateIdentity below would violate that).
		if _, err := h.Tenancy.AddMembership(ctx, t.ExistingUserID, tenant.ID, tenancy.RoleAdmin); err != nil {
			return "", "", fmt.Errorf("grant admin membership: %w", err)
		}
		if h.Audit != nil {
			if err := h.Audit.Record(ctx, audit.Event{
				Actor:    t.ExistingUserID,
				Action:   "organization.self_signup",
				Detail:   fmt.Sprintf("organization %q created via github:%s (additional organization)", organization.Name, t.Login),
				TenantID: tenant.ID,
			}); err != nil {
				slog.WarnContext(ctx, "audit record failed", "err", err)
			}
		}
		return t.ExistingUserID, tenant.ID, nil
	}

	user, err := h.Tenancy.CreateUser(ctx, tenant.ID, t.Email)
	if err != nil {
		return "", "", fmt.Errorf("create user: %w", err)
	}
	if _, err := h.Tenancy.AddMembership(ctx, user.ID, tenant.ID, tenancy.RoleAdmin); err != nil {
		return "", "", fmt.Errorf("grant admin membership: %w", err)
	}
	if _, err := h.Store.CreateIdentity(ctx, t.Subject, user.ID, Profile{Login: t.Login, Name: t.Name, AvatarURL: t.AvatarURL}); err != nil {
		return "", "", fmt.Errorf("create identity: %w", err)
	}

	if h.Audit != nil {
		if err := h.Audit.Record(ctx, audit.Event{
			Actor:    user.ID,
			Action:   "organization.self_signup",
			Detail:   fmt.Sprintf("organization %q created via github:%s", organization.Name, t.Login),
			TenantID: tenant.ID,
		}); err != nil {
			slog.WarnContext(ctx, "audit record failed", "err", err)
		}
	}
	return user.ID, tenant.ID, nil
}

// SignInAfterOnboarding creates a session for (userID, tenantID) and
// sets its cookie on c — CompleteOnboarding/CompleteSelectOrganization's
// shared final step, exported for internal/api's JSON endpoints to call
// (see createSession's doc for why signIn's own HTML-redirect shape
// doesn't fit those callers).
func (h *Handler) SignInAfterOnboarding(c *gin.Context, userID, tenantID string, profile Profile) error {
	return h.createSession(c, userID, tenantID, profile)
}

// CompleteSelectOrganization verifies organizationID is actually one of
// t.UserID's live organizations (never trusting the client's own claim
// — the same defense-in-depth posture as every other admin action that
// re-derives authority server-side) and, if so, signs into any one live
// tenant t.UserID has membership in within it. See
// tenancy.Store.ListTenantsForUserInOrg's doc for why "any one" is
// correct: multi-tenant membership within one organization is what the
// existing org/tenant switcher already covers, this step only needs to
// land somewhere real.
func (h *Handler) CompleteSelectOrganization(ctx context.Context, t SelectOrganizationToken, organizationID string) (tenantID string, err error) {
	tenants, err := h.Tenancy.ListTenantsForUserInOrg(ctx, t.UserID, organizationID, tenancy.TenantListFilter{Limit: 1})
	if err != nil {
		return "", fmt.Errorf("list tenants for user in org: %w", err)
	}
	if len(tenants.Records) == 0 {
		return "", ErrNotFound
	}
	return tenants.Records[0].ID, nil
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

	payload := url.Values{
		"sub": {t.Subject},
		"em":  {t.Email},
		"lg":  {t.Login},
		"nm":  {t.Name},
		"av":  {t.AvatarURL},
		"eu":  {t.ExistingUserID},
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
		Subject:        vals.Get("sub"),
		Email:          vals.Get("em"),
		Login:          vals.Get("lg"),
		Name:           vals.Get("nm"),
		AvatarURL:      vals.Get("av"),
		ExistingUserID: vals.Get("eu"),
		ExpiresAt:      expiresAt,
		Nonce:          nonce,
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
		Subject:        vals.Get("sub"),
		Email:          vals.Get("em"),
		Login:          vals.Get("lg"),
		Name:           vals.Get("nm"),
		AvatarURL:      vals.Get("av"),
		ExistingUserID: vals.Get("eu"),
		ExpiresAt:      expiresAt,
		Nonce:          vals.Get("n"),
	}, nil
}

// SignSelectOrganizationToken mirrors SignOnboardingToken for
// SelectOrganizationToken.
func SignSelectOrganizationToken(t SelectOrganizationToken) string {
	nonce := randomNonce()
	t.Nonce = nonce
	t.ExpiresAt = time.Now().Add(onboardingTokenTTL)

	payload := url.Values{
		"uid": {t.UserID},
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
		UserID:    vals.Get("uid"),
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
