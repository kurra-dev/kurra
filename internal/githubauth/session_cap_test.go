package githubauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/session"
)

// lifetimeSessions records the absolute lifetime each Create asked for.
type lifetimeSessions struct {
	fakeSessions
	lifetimes []time.Duration
}

func (s *lifetimeSessions) Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (string, session.Session, error) {
	s.lifetimes = append(s.lifetimes, maxLifetime)
	return s.fakeSessions.Create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, authTime)
}

// A session an onboarding token minted from another session creates ends no
// later than that session, and one past it is refused.
func TestSignInAfterOnboarding_EndsNoLaterThanTheSessionItCameFrom(t *testing.T) {
	sessions := &lifetimeSessions{}
	h := &Handler{Tenancy: fakeTenancy{}, Org: fakeOrg{}, Sessions: sessions,
		Config: Config{SessionMaxLifetime: 30 * 24 * time.Hour, SessionIdleTimeout: time.Hour}}
	signIn := func(notAfter time.Time) error {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/oauth/github/onboarding", nil)
		return h.SignInAfterOnboarding(c, "u1", "t1", Profile{}, notAfter, session.Origin{})
	}

	if err := signIn(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(sessions.lifetimes) != 1 || sessions.lifetimes[0] > time.Minute {
		t.Fatalf("lifetimes = %v, want one of at most a minute", sessions.lifetimes)
	}
	if err := signIn(time.Now().Add(-time.Second)); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("err = %v, want ErrSessionExpired", err)
	}
	if err := signIn(time.Time{}); err != nil || sessions.lifetimes[len(sessions.lifetimes)-1] != 30*24*time.Hour {
		t.Fatalf("a sign-in-time token: err %v, lifetimes %v; want the configured lifetime", err, sessions.lifetimes)
	}
}

// The onboarding token round-trips the cutoff.
func TestOnboardingToken_CarriesItsSessionCutoff(t *testing.T) {
	notAfter := time.Now().Add(time.Hour).Truncate(time.Second)
	got, err := PeekOnboardingToken(SignOnboardingToken(OnboardingToken{Email: "a@example.com", NotAfter: notAfter}))
	if err != nil || !got.NotAfter.Equal(notAfter) {
		t.Fatalf("NotAfter = %v, %v; want %v", got.NotAfter, err, notAfter)
	}
}
