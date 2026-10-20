package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

const (
	// verifyTimeout bounds the whole probe: dial, TLS and the response header.
	verifyTimeout = 5 * time.Second
	// verifyCooldown is the minimum gap between two verifications of one
	// credential on this instance.
	verifyCooldown = 5 * time.Second
	// verifyUserAgent names the probe in the upstream's logs.
	verifyUserAgent = "kurra-credential-verify"
)

type verifyUpstreamCredentialRequest struct {
	RegistryID string `json:"registry_id"`
} //@name VerifyUpstreamCredentialRequest

// verifyUpstreamCredentialResponse is the result of one probe. A failed probe
// is still a 200: the request was valid, the answer is `ok: false`.
type verifyUpstreamCredentialResponse struct {
	// OK is true when the upstream answered 2xx or 3xx with the credential
	// applied.
	OK bool `json:"ok"`
	// Status is the upstream's HTTP status; absent when it was not reached.
	Status int `json:"status,omitempty"`
	// Reachable is true when the upstream answered at all, whatever the
	// status.
	Reachable bool `json:"reachable"`
	// Message is a fixed, human-readable sentence. It never carries the
	// secret, the URL, or a raw network error.
	Message   string    `json:"message"`
	CheckedAt time.Time `json:"checked_at"`
} //@name VerifyUpstreamCredentialResponse

// cooldownGate admits one call per key per interval.
type cooldownGate struct {
	mu       sync.Mutex
	last     map[string]time.Time
	interval time.Duration
}

func newCooldownGate(interval time.Duration) *cooldownGate {
	return &cooldownGate{last: map[string]time.Time{}, interval: interval}
}

// allow reports whether key may proceed; when not, how long to wait.
func (g *cooldownGate) allow(key string, now time.Time) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if prev, ok := g.last[key]; ok {
		if wait := g.interval - now.Sub(prev); wait > 0 {
			return false, wait
		}
	}
	if len(g.last) > 1024 {
		for k, t := range g.last {
			if now.Sub(t) >= g.interval {
				delete(g.last, k)
			}
		}
	}
	g.last[key] = now
	return true, 0
}

// verifyClient returns the client the probe uses: the deployment's shared
// upstream client (same SSRF-guarded transport as every registry fetch:
// resolve-then-dial validation through internal/netguard, honouring the
// private-network rules and the organisation's allowlist), with redirects
// not followed and a hard timeout. It never falls back to a plain client.
func verifyClient(deps Deps) *http.Client {
	base := deps.UpstreamHTTPClient
	if base == nil {
		base = registry.NewUpstreamHTTPClient()
	}
	c := *base
	c.Timeout = verifyTimeout
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// verifyUpstreamCredentialHandler probes a mirror's upstream with the
// credential applied.
//
// @Summary		Verify an upstream credential
// @Description	Requires the `credentials:write` permission on `tenant_id`. Sends one GET to the
// @Description	`upstream_url` of the named mirror with the credential applied the way an upstream
// @Description	fetch applies it, through the same SSRF-guarded transport (private addresses are refused
// @Description	unless the organisation allowlists them), 5 second timeout, redirects not followed.
// @Description	The secret is never returned or logged. The result is a 200 even when the probe fails:
// @Description	`ok` is true for a 2xx or 3xx answer, `reachable` for any answer. Not a full test of an
// @Description	upstream that needs a token exchange first (such as a container registry): it sends the
// @Description	credential directly. One verification per credential per 5 seconds (429 otherwise).
// @Tags			upstream-credentials
// @Accept			json
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id				path	string								true	"Tenant ID"
// @Param			upstream_credential_id	path	string								true	"Upstream credential ID"
// @Param			body					body	verifyUpstreamCredentialRequest	true	"The mirror to probe"
// @Success		200	{object}	verifyUpstreamCredentialResponse
// @Failure		400	{object}	ErrorEnvelope	"bad_request: malformed body"
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		404	{object}	ErrorEnvelope	"not_found: credential or registry"
// @Failure		422	{object}	ErrorEnvelope	"validation_error: registry_id missing, not a mirror with an http(s) upstream_url, or an upstream_url outside the credential's allowed_upstreams (nothing is sent)"
// @Failure		429	{object}	ErrorEnvelope	"rate_limited: verified too recently; carries Retry-After"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/upstream-credentials/{upstream_credential_id}/verify [post]
func verifyUpstreamCredentialHandler(deps Deps) gin.HandlerFunc {
	gate := newCooldownGate(verifyCooldown)
	client := verifyClient(deps)
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		var req verifyUpstreamCredentialRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			WriteError(c, http.StatusBadRequest, CodeBadRequest, "invalid request body")
			return
		}
		req.RegistryID = strings.TrimSpace(req.RegistryID)
		if req.RegistryID == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "registry_id is required",
				FieldError{Field: "registry_id", Message: "is required"})
			return
		}

		credID := c.Param("upstream_credential_id")
		ctx := c.Request.Context()
		resolved, err := deps.UpstreamCredentials.Resolve(ctx, tenantID, credID)
		if err != nil {
			writeUpstreamCredentialError(c, err, "resolve upstream credential for verify")
			return
		}
		if deps.Registries == nil {
			WriteInternalError(c, errors.New("registries store not configured"), "verify upstream credential")
			return
		}
		reg, err := deps.Registries.Get(ctx, tenantID, req.RegistryID)
		if errors.Is(err, registries.ErrNotFound) {
			WriteError(c, http.StatusNotFound, CodeNotFound, "registry not found")
			return
		}
		if err != nil {
			WriteInternalError(c, err, "get registry for verify")
			return
		}
		target, err := url.Parse(reg.UpstreamURL)
		if reg.Kind != registries.KindMirror || err != nil || reg.UpstreamURL == "" ||
			(target.Scheme != "http" && target.Scheme != "https") || target.Hostname() == "" {
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "registry_id must name a mirror with an http(s) upstream_url",
				FieldError{Field: "registry_id", Message: "must name a mirror with an http(s) upstream_url"})
			return
		}

		// The probe sends the secret to the mirror's upstream: only where the
		// credential is bound to go. Nothing is sent and no cooldown is used.
		if !upstreamcred.BoundTo(resolved.AllowedUpstreams, reg.UpstreamURL) {
			recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialVerify, tenantID,
				fmt.Sprintf("credential_id=%s registry_id=%s refused=not_bound", credID, reg.ID))
			WriteError(c, http.StatusUnprocessableEntity, CodeValidationError, "the mirror's upstream_url is not covered by the credential's allowed_upstreams",
				FieldError{Field: "registry_id", Message: "is not covered by the credential's allowed_upstreams"})
			return
		}

		if ok, wait := gate.allow(tenantID+"/"+credID, time.Now()); !ok {
			secs := int(wait.Seconds()) + 1
			c.Header("Retry-After", strconv.Itoa(secs))
			WriteError(c, http.StatusTooManyRequests, CodeRateLimited, "this credential was verified a moment ago; try again shortly")
			return
		}

		result := probeUpstream(ctx, client, PrincipalFrom(c).OrganizationID, target.String(), registry.Credential{
			Scheme: resolved.Scheme, Token: resolved.Secret, Username: resolved.Username, Password: resolved.Secret,
		})

		// The detail names ids and the outcome only: no URL, no secret, no
		// upstream-supplied text.
		recordUpstreamCredentialAudit(c, deps, audit.ActionUpstreamCredentialVerify, tenantID,
			fmt.Sprintf("credential_id=%s registry_id=%s ok=%t reachable=%t status=%d", credID, reg.ID, result.OK, result.Reachable, result.Status))
		c.JSON(http.StatusOK, result)
	}
}

// probeUpstream performs the bounded GET and turns the outcome, whatever it
// is, into a response with a fixed message.
func probeUpstream(ctx context.Context, client *http.Client, orgID, target string, cred registry.Credential) verifyUpstreamCredentialResponse {
	out := verifyUpstreamCredentialResponse{CheckedAt: time.Now().UTC()}

	ctx, cancel := context.WithTimeout(netguard.ContextWithOrgID(ctx, orgID), verifyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		out.Message = "The mirror's upstream URL could not be used."
		return out
	}
	req.Header.Set("User-Agent", verifyUserAgent)
	req.Header.Set("Accept", "*/*")
	registry.ApplyCredential(req, cred)

	resp, err := client.Do(req)
	if err != nil {
		out.Message = describeProbeError(err)
		return out
	}
	_ = resp.Body.Close()

	out.Reachable = true
	out.Status = resp.StatusCode
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		out.OK = true
		out.Message = "The upstream accepted the credential."
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		out.OK = true
		out.Message = "The upstream answered with a redirect, which was not followed; it did not reject the credential."
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		out.Message = "The upstream rejected the credential."
	case resp.StatusCode == http.StatusNotFound:
		out.Message = "The upstream answered 404 for the mirror's URL; the credential was not rejected but could not be confirmed."
	case resp.StatusCode == http.StatusTooManyRequests:
		out.Message = "The upstream is rate limiting kurra; try again later."
	case resp.StatusCode >= 500:
		out.Message = "The upstream reported a server error."
	default:
		out.Message = "The upstream answered with an unexpected status."
	}
	return out
}

// describeProbeError maps a transport error to a fixed sentence. The raw
// error is never returned: it can carry the URL, resolved addresses and
// library detail.
func describeProbeError(err error) string {
	var dnsErr *net.DNSError
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	var tlsHeader tls.RecordHeaderError
	switch {
	case strings.Contains(err.Error(), "not a safe fetch target"):
		return "The upstream address is a private or internal network address, which kurra is not allowed to reach."
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return "The upstream did not answer within 5 seconds."
	case errors.Is(err, context.Canceled):
		return "The check was cancelled."
	case errors.As(err, &dnsErr):
		return "The upstream host name could not be resolved."
	case errors.As(err, &certErr), errors.As(err, &hostErr), errors.As(err, &invalidErr), errors.As(err, &tlsHeader):
		return "The upstream's TLS certificate could not be verified."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "The upstream refused the connection."
	default:
		return "The upstream could not be reached."
	}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
