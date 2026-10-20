package githubauth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/oauthcode"
)

// recordingCodes is a shared single-use store that remembers every key and
// expiry it was asked to consume.
type recordingCodes struct {
	oauthcode.Store
	keys    []string
	expires []time.Time
}

func (r *recordingCodes) Consume(ctx context.Context, nonce string, expiresAt time.Time) (bool, error) {
	r.keys = append(r.keys, nonce)
	r.expires = append(r.expires, expiresAt)
	return r.Store.Consume(ctx, nonce, expiresAt)
}

type failingCodes struct{}

func (failingCodes) Consume(context.Context, string, time.Time) (bool, error) {
	return false, errors.New("store down")
}

// A token redeems once across every replica sharing the store: two callers
// holding nothing but the store cannot both redeem it.
func TestSelectOrgToken_RedeemsOnceAcrossReplicas(t *testing.T) {
	shared := oauthcode.NewMemory()
	tok := SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42", Login: "octocat", Email: "o@example.com"})

	if _, err := ParseAndConsumeSelectOrganizationToken(context.Background(), shared, tok); err != nil {
		t.Fatalf("first redemption: %v", err)
	}
	if _, err := ParseAndConsumeSelectOrganizationToken(context.Background(), shared, tok); !errors.Is(err, ErrTokenUsed) {
		t.Fatalf("replay on another replica = %v, want ErrTokenUsed", err)
	}
}

func TestOnboardingToken_RedeemsOnceAcrossReplicas(t *testing.T) {
	shared := oauthcode.NewMemory()
	tok := SignOnboardingToken(OnboardingToken{Subject: "42", Login: "octocat", Email: "o@example.com"})

	if _, err := ParseAndConsumeOnboardingToken(context.Background(), shared, tok); err != nil {
		t.Fatalf("first redemption: %v", err)
	}
	if _, err := ParseAndConsumeOnboardingToken(context.Background(), shared, tok); !errors.Is(err, ErrTokenUsed) {
		t.Fatalf("replay on another replica = %v, want ErrTokenUsed", err)
	}
}

// No store, or a failing one, refuses the token and never returns it.
func TestParseAndConsume_FailsClosedWithoutAWorkingStore(t *testing.T) {
	onb := SignOnboardingToken(OnboardingToken{Subject: "42"})
	sel := SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42"})
	ctx := context.Background()

	for name, codes := range map[string]oauthcode.Store{"nil": nil, "failing": failingCodes{}} {
		got, err := ParseAndConsumeOnboardingToken(ctx, codes, onb)
		if !errors.Is(err, ErrTokenStoreUnavailable) || got.Subject != "" {
			t.Errorf("%s store, onboarding: token %+v, err %v; want ErrTokenStoreUnavailable and no token", name, got, err)
		}
		gotSel, err := ParseAndConsumeSelectOrganizationToken(ctx, codes, sel)
		if !errors.Is(err, ErrTokenStoreUnavailable) || gotSel.Subject != "" {
			t.Errorf("%s store, select-org: token %+v, err %v; want ErrTokenStoreUnavailable and no token", name, gotSel, err)
		}
	}
	// A store failure is not "already used".
	if _, err := ParseAndConsumeOnboardingToken(ctx, failingCodes{}, onb); errors.Is(err, ErrTokenUsed) {
		t.Errorf("store failure reported as ErrTokenUsed")
	}
}

// Each token type records its nonce under its own prefix, outliving the
// token's own expiry.
func TestConsume_KeysArePurposePrefixed(t *testing.T) {
	rec := &recordingCodes{Store: oauthcode.NewMemory()}
	ctx := context.Background()

	onb := SignOnboardingToken(OnboardingToken{Subject: "42"})
	sel := SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42"})
	onbTok, err := ParseAndConsumeOnboardingToken(ctx, rec, onb)
	if err != nil {
		t.Fatal(err)
	}
	selTok, err := ParseAndConsumeSelectOrganizationToken(ctx, rec, sel)
	if err != nil {
		t.Fatal(err)
	}

	if want := "github-onboarding:" + onbTok.Nonce; rec.keys[0] != want {
		t.Errorf("onboarding key = %q, want %q", rec.keys[0], want)
	}
	if want := "github-select-org:" + selTok.Nonce; rec.keys[1] != want {
		t.Errorf("select-org key = %q, want %q", rec.keys[1], want)
	}
	if !rec.expires[0].After(onbTok.ExpiresAt) || !rec.expires[1].After(selTok.ExpiresAt) {
		t.Errorf("store expiry %v / %v must be past the token expiry %v / %v", rec.expires[0], rec.expires[1], onbTok.ExpiresAt, selTok.ExpiresAt)
	}
}

// The two token types never share a nonce space: a nonce recorded as one type
// does not mark the other used.
func TestOnboardingAndSelectOrgNonceDoNotCollide(t *testing.T) {
	shared := oauthcode.NewMemory()
	ctx := context.Background()
	if err := consumeOnce(ctx, shared, consumePurposeOnboarding, "n1", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := consumeOnce(ctx, shared, consumePurposeSelectOrg, "n1", time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("select-org nonce collided with onboarding: %v", err)
	}
	if err := consumeOnce(ctx, shared, consumePurposeOnboarding, "", time.Now().Add(time.Minute)); !errors.Is(err, ErrTokenStoreUnavailable) {
		t.Fatalf("nonce-less token = %v, want it refused", err)
	}
}

// A select-organization token carries the time of the sign-in that produced it.
func TestSelectOrgTokenIssuedAtSurvivesRoundTrip(t *testing.T) {
	before := time.Now().Add(-time.Second)
	got, err := PeekSelectOrganizationToken(SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42"}))
	if err != nil {
		t.Fatal(err)
	}
	if got.IssuedAt.Before(before) || got.IssuedAt.After(time.Now().Add(time.Second)) {
		t.Fatalf("IssuedAt = %v, want about now", got.IssuedAt)
	}
}

// The issue time is covered by the signature, so it cannot be backdated.
func TestSelectOrgTokenTamperedIssuedAtRejected(t *testing.T) {
	tok := SignSelectOrganizationToken(SelectOrganizationToken{Subject: "42"})
	encoded, sig, _ := strings.Cut(tok, ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	vals, err := url.ParseQuery(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	vals.Set("it", "1000")
	forged := base64.RawURLEncoding.EncodeToString([]byte(vals.Encode())) + "." + sig

	if _, err := PeekSelectOrganizationToken(forged); err == nil {
		t.Fatal("a select-organization token with a rewritten issue time was accepted")
	}
}

// A token without a signed issue time (minted before it existed) reads as
// zero, not an error.
func TestSelectOrgTokenWithoutIssuedAtIsZero(t *testing.T) {
	payload := url.Values{
		"typ": {tokenTypeSelectOrg},
		"sub": {"42"},
		"x":   {"9999999999"},
		"n":   {"abc"},
	}.Encode()
	got, err := PeekSelectOrganizationToken(encodeSignedPayload(payload))
	if err != nil {
		t.Fatal(err)
	}
	if !got.IssuedAt.IsZero() {
		t.Fatalf("IssuedAt = %v, want zero", got.IssuedAt)
	}
}

// An onboarding token minted from a session carries the user whose sign-in
// that session descends from.
func TestOnboardingToken_CarriesRootUser(t *testing.T) {
	got, err := PeekOnboardingToken(SignOnboardingToken(OnboardingToken{Email: "a@example.com", RootUserID: "root-1", AuthTime: time.Now().Add(-time.Hour)}))
	if err != nil || got.RootUserID != "root-1" {
		t.Fatalf("RootUserID = %q, %v; want root-1", got.RootUserID, err)
	}
	fresh, err := PeekOnboardingToken(SignOnboardingToken(OnboardingToken{Email: "a@example.com"}))
	if err != nil || fresh.RootUserID != "" || !fresh.AuthTime.IsZero() {
		t.Fatalf("a sign-in-time token: root %q, authTime %v, %v; want neither", fresh.RootUserID, fresh.AuthTime, err)
	}
}
