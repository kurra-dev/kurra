package s3

import (
	"context"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

	"github.com/kurra-dev/kurra/internal/storage"
)

// fakeSTS stands in for sts.Client: it records every AssumeRole input and
// answers with credentials that expire after lifetime, so these tests run
// with no AWS dependency.
type fakeSTS struct {
	lifetime time.Duration

	mu     sync.Mutex
	inputs []sts.AssumeRoleInput
	expiry time.Time // the last expiry handed out
}

func (f *fakeSTS) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputs = append(f.inputs, *in)
	f.expiry = time.Now().Add(f.lifetime)
	exp := f.expiry
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{
		AccessKeyId:     aws.String("AKIAFAKE"),
		SecretAccessKey: aws.String("fake-secret"),
		SessionToken:    aws.String("fake-token"),
		Expiration:      &exp,
	}}, nil
}

func (f *fakeSTS) calls() []sts.AssumeRoleInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sts.AssumeRoleInput(nil), f.inputs...)
}

func (f *fakeSTS) lastExpiry() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.expiry
}

func assumedStore(fake *fakeSTS, ttl time.Duration) *Store {
	return NewAssumeRole(AssumeRoleConfig{
		Bucket: "tenant-bucket", Region: "us-east-1", PublicEndpoint: "https://s3.us-east-1.amazonaws.com",
		RoleARN:    "arn:aws:iam::123456789012:role/tenant-bucket",
		ExternalID: "kurra_ext_test", STSClient: fake, PresignTTL: ttl,
	})
}

// signedExpires is the X-Amz-Expires a presigned URL carries.
func signedExpires(t *testing.T, rawURL string) time.Duration {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse presigned URL: %v", err)
	}
	secs, err := strconv.Atoi(u.Query().Get("X-Amz-Expires"))
	if err != nil {
		t.Fatalf("presigned URL has no X-Amz-Expires: %v", err)
	}
	return time.Duration(secs) * time.Second
}

// aws.NewCredentialsCache, not hand-rolled caching, does the work of reusing
// a session: two presigns trigger one sts:AssumeRole call.
func TestNewAssumeRole_ReusesCachedCredentials(t *testing.T) {
	fake := &fakeSTS{lifetime: time.Hour}
	s := assumedStore(fake, 0)

	ctx := context.Background()
	for _, key := range []string{"k1", "k2"} {
		if _, err := s.PresignGet(ctx, key, storage.PresignOptions{TTL: time.Minute}); err != nil {
			t.Fatalf("PresignGet %s: %v", key, err)
		}
	}
	if n := len(fake.calls()); n != 1 {
		t.Fatalf("AssumeRole called %d times, want 1", n)
	}
}

// A session lasts an hour, which every IAM role allows by default, and is
// requested for the role and external ID the tenant configured.
func TestNewAssumeRole_RequestsAnHourSessionForTheTenantsRole(t *testing.T) {
	fake := &fakeSTS{lifetime: time.Hour}
	s := assumedStore(fake, 0)

	if _, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: time.Minute}); err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	calls := fake.calls()
	if len(calls) != 1 {
		t.Fatalf("AssumeRole called %d times, want 1", len(calls))
	}
	in := calls[0]
	if got := aws.ToInt32(in.DurationSeconds); got != 3600 {
		t.Fatalf("DurationSeconds = %d, want 3600", got)
	}
	if aws.ToString(in.RoleArn) != "arn:aws:iam::123456789012:role/tenant-bucket" {
		t.Fatalf("RoleArn = %q", aws.ToString(in.RoleArn))
	}
	if aws.ToString(in.ExternalId) != "kurra_ext_test" {
		t.Fatalf("ExternalId = %q", aws.ToString(in.ExternalId))
	}
	if aws.ToString(in.RoleSessionName) == "" {
		t.Fatal("RoleSessionName is empty")
	}
}

// A URL signed with an assumed role's credentials stops working when the
// session does, so its lifetime is never longer than the credentials'.
func TestPresignGet_NeverOutlivesTheSigningCredentials(t *testing.T) {
	// The fake hands out ten-minute credentials whatever was asked for.
	fake := &fakeSTS{lifetime: 10 * time.Minute}
	s := assumedStore(fake, 0)

	before := time.Now()
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: 30 * time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	credsExpire := fake.lastExpiry()

	if p.ExpiresAt.After(credsExpire) {
		t.Fatalf("ExpiresAt %v is later than the credentials' expiry %v", p.ExpiresAt, credsExpire)
	}
	if p.ExpiresAt.Before(credsExpire.Add(-time.Second)) {
		t.Fatalf("ExpiresAt %v is more than a second before the credentials' expiry %v: the URL is shorter than it has to be", p.ExpiresAt, credsExpire)
	}
	if !p.ExpiresAt.After(before) {
		t.Fatalf("ExpiresAt %v is not in the future", p.ExpiresAt)
	}
	// The URL itself carries the shortened lifetime, not the requested one.
	if signed := signedExpires(t, p.URL); before.Add(signed).After(credsExpire) {
		t.Fatalf("URL signed for %v, ending after the credentials' expiry %v", signed, credsExpire)
	}
}

// A session that has already ended cannot sign anything.
func TestPresignGet_RefusesCredentialsThatHaveExpired(t *testing.T) {
	fake := &fakeSTS{lifetime: -time.Minute}
	s := assumedStore(fake, 0)
	if _, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{}); err == nil {
		t.Fatal("PresignGet signed with expired credentials")
	}
}

// The credentials cache replaces a session some time before it ends, and
// reports that earlier point as the credentials' expiry. A URL's lifetime is
// still bounded by the real end of the session: a store whose default TTL is
// as long as the cap keeps handing out URLs that long, not ones cut short by
// the refresh window.
func TestPresignGet_RefreshWindowDoesNotShortenURLs(t *testing.T) {
	for _, defaultTTL := range []time.Duration{0, 30 * time.Minute, 45 * time.Minute} {
		fake := &fakeSTS{lifetime: time.Hour}
		s := assumedStore(fake, defaultTTL)

		want := defaultTTL
		if want == 0 {
			want = 15 * time.Minute
		}
		p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{})
		if err != nil {
			t.Fatalf("default TTL %v: PresignGet: %v", defaultTTL, err)
		}
		if got := signedExpires(t, p.URL); got != want {
			t.Fatalf("default TTL %v: URL signed for %v, want %v", defaultTTL, got, want)
		}
	}
}

// A requested TTL above what an hour-long session can back is capped at 45
// minutes: the session lasts an hour, and the margin covers clock skew and
// a refresh in flight.
func TestPresignGet_AssumedRoleCapsTTLAt45Minutes(t *testing.T) {
	fake := &fakeSTS{lifetime: time.Hour}
	s := assumedStore(fake, time.Minute)

	before := time.Now()
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: 6 * time.Hour})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if got := signedExpires(t, p.URL); got != 45*time.Minute {
		t.Fatalf("URL signed for %v, want 45m", got)
	}
	want := before.Add(45 * time.Minute)
	if p.ExpiresAt.Before(want.Add(-5*time.Second)) || p.ExpiresAt.After(want.Add(5*time.Second)) {
		t.Fatalf("ExpiresAt = %v, want about %v", p.ExpiresAt, want)
	}
	if p.ExpiresAt.After(fake.lastExpiry()) {
		t.Fatalf("ExpiresAt %v is later than the credentials' expiry %v", p.ExpiresAt, fake.lastExpiry())
	}
}

// The cap also applies to the store's own default TTL.
func TestNewAssumeRole_CapsTheConfiguredDefaultTTL(t *testing.T) {
	fake := &fakeSTS{lifetime: 3 * time.Hour} // longer than any session, so only the cap applies
	s := assumedStore(fake, 6*time.Hour)

	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if got := signedExpires(t, p.URL); got != 45*time.Minute {
		t.Fatalf("URL signed for %v, want the 45m cap", got)
	}
}

// Without an assumed role there is no session cap: the URL lives as long as
// asked, up to what SigV4 allows.
func TestPresignGet_StaticCredentialsAreNotCappedBelowTheRequest(t *testing.T) {
	s, err := New(context.Background(), Config{
		Bucket: "b", Region: "us-east-1", Endpoint: "http://rustfs:9000", PublicEndpoint: "http://rustfs:9000",
		ForcePathStyle: true, AccessKeyID: "x", SecretAccessKey: "y",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	p, err := s.PresignGet(ctx, "k", storage.PresignOptions{TTL: 2 * time.Hour})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if got := signedExpires(t, p.URL); got != 2*time.Hour {
		t.Fatalf("URL signed for %v, want 2h", got)
	}
	p, err = s.PresignGet(ctx, "k", storage.PresignOptions{TTL: 30 * 24 * time.Hour})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if got := signedExpires(t, p.URL); got != 7*24*time.Hour {
		t.Fatalf("URL signed for %v, want SigV4's 7d maximum", got)
	}
	p, err = s.PresignGet(ctx, "k", storage.PresignOptions{})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if got := signedExpires(t, p.URL); got != 15*time.Minute {
		t.Fatalf("URL signed for %v, want the 15m default", got)
	}
}

// An assumed-role store signs for the public endpoint when one is set.
func TestNewAssumeRole_PresignsForThePublicEndpoint(t *testing.T) {
	fake := &fakeSTS{lifetime: time.Hour}
	s := NewAssumeRole(AssumeRoleConfig{
		Bucket: "b", Region: "eu-west-2", RoleARN: "arn:aws:iam::1:role/r", ExternalID: "e",
		PublicEndpoint: "https://s3.vpce.example.com", ForcePathStyle: true, STSClient: fake,
	})
	p, err := s.PresignGet(context.Background(), "k", storage.PresignOptions{TTL: time.Minute})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if p.Host != "s3.vpce.example.com" {
		t.Fatalf("Host = %q", p.Host)
	}
	if u, _ := url.Parse(p.URL); u.Host != "s3.vpce.example.com" {
		t.Fatalf("URL host = %q", u.Host)
	}
}
