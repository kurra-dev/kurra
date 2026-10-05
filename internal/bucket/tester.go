package bucket

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ProbeTTL is how long the public-endpoint probe URL stays valid.
const ProbeTTL = 10 * time.Minute

// publicCheckTimeout bounds kurra's own fetch of the probe URL.
const publicCheckTimeout = 10 * time.Second

// Errors a connection test or a marker check reports about ownership.
var (
	// ErrMarkerMismatch means the bucket's ownership marker names another
	// tenant.
	ErrMarkerMismatch = errors.New("bucket: this bucket belongs to another kurra tenant")
	// ErrMarkerMissing means the bucket has no ownership marker, so it is
	// not the bucket this tenant has been using.
	ErrMarkerMissing = errors.New("bucket: this bucket has no kurra ownership marker")
)

// PublicStatus is the outcome of the public-endpoint check.
type PublicStatus string //@name BucketPublicEndpointStatus

// Public-endpoint check outcomes. Unreachable is normal when the public
// address is only reachable from client networks.
const (
	PublicOK                PublicStatus = "ok"
	PublicSignatureMismatch PublicStatus = "signature_mismatch"
	PublicAccessDenied      PublicStatus = "access_denied"
	PublicTLSError          PublicStatus = "tls_error"
	PublicDNSError          PublicStatus = "dns_error"
	PublicTimeout           PublicStatus = "timeout"
	PublicUnreachable       PublicStatus = "unreachable"
	PublicError             PublicStatus = "error"
	PublicNotChecked        PublicStatus = "not_checked"
	PublicCannotPresign     PublicStatus = "cannot_presign"
)

// PublicCheck is the public-endpoint check: whether a URL presigned for the
// public endpoint works when fetched from kurra, plus a probe URL an admin
// can fetch from a client network.
type PublicCheck struct {
	Status PublicStatus
	// Host is the host the probe URL was signed for.
	Host string
	// Detail is the S3 error code or HTTP status behind a failure.
	Detail string
	// ProbeURL is a presigned GET of the ownership marker, valid until
	// ProbeExpiresAt. It answers 200 from any network that can reach
	// storage.
	ProbeURL       string
	ProbeExpiresAt time.Time
}

// TestResult is a connection test of a tenant's saved bucket config.
type TestResult struct {
	// EndpointErr is nil when kurra reached the bucket through its endpoint,
	// read it, and holds its ownership marker.
	EndpointErr error
	// CanPresign reports whether the bucket's store mints presigned URLs.
	CanPresign bool
	Public     PublicCheck
}

// Tester verifies a tenant's bucket config actually works — the backing
// piece for the admin console's "Test connection" action. Deliberately
// separate from ClientCache: a probe must never perturb (or be served stale
// from) the persistent client a real request path is relying on. Every call
// builds and discards its own client.
type Tester interface {
	// Test checks b for tenantID: the bucket exists and can be read through
	// its endpoint; its ownership marker is this tenant's (written on the
	// first successful test); and a URL presigned for the public endpoint
	// works. For AuthModeAssumeRole it assumes the role first.
	Test(ctx context.Context, tenantID string, b ResolvedBucket) TestResult

	// VerifyMarker reads b's ownership marker through b's own settings and
	// returns nil only if it names tenantID — proof that changed connection
	// settings still reach the same bucket.
	VerifyMarker(ctx context.Context, tenantID string, b ResolvedBucket) error
}

type tester struct {
	sts        STSSource
	presignTTL time.Duration
	// httpClient fetches probe URLs; nil means the netguard-checked client
	// matching the bucket's private-endpoint approval.
	httpClient *http.Client
}

// NewTester returns a Tester using stsSource — the same shared AWS identity
// ClientCache uses to assume an AuthModeAssumeRole tenant's role.
func NewTester(stsSource STSSource, presignTTL time.Duration) Tester {
	return &tester{sts: stsSource, presignTTL: presignTTL}
}

func (t *tester) Test(ctx context.Context, tenantID string, b ResolvedBucket) TestResult {
	res := TestResult{Public: PublicCheck{Status: PublicNotChecked}}
	store, err := newStore(ctx, t.sts, t.presignTTL, b)
	if err != nil {
		res.EndpointErr = err
		return res
	}
	_, res.CanPresign = store.(storage.Presigner)
	if checker, ok := store.(storage.BucketChecker); ok {
		if err := checker.BucketExists(ctx); err != nil {
			res.EndpointErr = err
			return res
		}
	}
	owner, found, err := ReadMarker(ctx, store)
	switch {
	case err != nil:
		res.EndpointErr = err
		return res
	case found && owner != tenantID:
		res.EndpointErr = ErrMarkerMismatch
		return res
	case !found:
		if err := WriteMarker(ctx, store, tenantID); err != nil {
			res.EndpointErr = err
			return res
		}
	}
	res.Public = t.checkPublic(ctx, store, tenantID, b)
	return res
}

func (t *tester) VerifyMarker(ctx context.Context, tenantID string, b ResolvedBucket) error {
	store, err := newStore(ctx, t.sts, t.presignTTL, b)
	if err != nil {
		return err
	}
	owner, found, err := ReadMarker(ctx, store)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrMarkerMissing
	case owner != tenantID:
		return ErrMarkerMismatch
	}
	return nil
}

// checkPublic presigns a GET of the ownership marker for the public endpoint
// and fetches it from kurra.
func (t *tester) checkPublic(ctx context.Context, store storage.Store, tenantID string, b ResolvedBucket) PublicCheck {
	presigner, ok := store.(storage.Presigner)
	if !ok {
		return PublicCheck{Status: PublicCannotPresign}
	}
	p, err := presigner.PresignGet(ctx, MarkerKey, storage.PresignOptions{TTL: ProbeTTL, ResponseContentType: "text/plain"})
	if err != nil {
		return PublicCheck{Status: PublicError, Detail: "presign failed"}
	}
	check := PublicCheck{Host: p.Host, ProbeURL: p.URL, ProbeExpiresAt: p.ExpiresAt}
	check.Status, check.Detail = t.fetchProbe(ctx, p.URL, tenantID, b.AllowPrivateEndpoint)
	return check
}

func (t *tester) fetchProbe(ctx context.Context, probeURL, tenantID string, allowPrivate bool) (PublicStatus, string) {
	client := t.httpClient
	if client == nil {
		base := registry.NewUpstreamHTTPClient()
		if allowPrivate {
			base = registry.NewPrivateAwareHTTPClient()
		}
		client = &http.Client{
			Transport:     base.Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	ctx, cancel := context.WithTimeout(ctx, publicCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return PublicError, "invalid probe URL"
	}
	resp, err := client.Do(req)
	if err != nil {
		return classifyTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		if strings.TrimSpace(string(body)) == tenantID {
			return PublicOK, ""
		}
		return PublicError, "the public endpoint answered with content that is not this bucket's"
	}
	code := s3ErrorCode(body)
	switch code {
	case "SignatureDoesNotMatch":
		return PublicSignatureMismatch, code
	case "AccessDenied":
		return PublicAccessDenied, code
	}
	if code == "" {
		code = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return PublicError, code
}

// s3ErrorCode extracts <Code> from an S3 XML error body.
func s3ErrorCode(body []byte) string {
	var e struct {
		Code string `xml:"Code"`
	}
	if xml.Unmarshal(body, &e) != nil {
		return ""
	}
	return e.Code
}

func classifyTransportError(err error) (PublicStatus, string) {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	var netErr net.Error
	var urlErr *url.Error
	switch {
	case errors.As(err, &dnsErr):
		return PublicDNSError, "the public host name does not resolve from kurra"
	case errors.As(err, &certErr), errors.As(err, &unknownAuthority), errors.As(err, &hostnameErr), errors.As(err, &recordErr):
		return PublicTLSError, "TLS handshake with the public endpoint failed"
	case errors.As(err, &netErr) && netErr.Timeout():
		return PublicTimeout, "the public endpoint did not answer in time"
	case errors.As(err, &urlErr):
		return PublicUnreachable, "kurra cannot connect to the public endpoint"
	}
	return PublicUnreachable, "kurra cannot connect to the public endpoint"
}
