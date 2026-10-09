package stack

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
)

// api is a small client for kurra's admin API, reached from the host over
// the published port.
type api struct {
	base  string
	token string
	http  *http.Client
}

func newAPI(base string, pool *x509.CertPool) *api {
	return &api{
		base: strings.TrimRight(base, "/"),
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		},
	}
}

// APIError is a non-2xx answer from kurra's admin API.
type APIError struct {
	Method string
	Path   string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("kurra %s %s: %d: %s", e.Method, e.Path, e.Status, truncate(e.Body, 400))
}

// StatusOf returns the HTTP status carried by err, or 0.
func StatusOf(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

func (a *api) do(ctx context.Context, method, path string, in, out any) error {
	_, err := a.doStatus(ctx, method, path, in, out)
	return err
}

// doStatus is do that also returns the HTTP status code.
func (a *api) doStatus(ctx context.Context, method, path string, in, out any) (int, error) {
	// A tenant's request-rate limit also covers its admin calls. A scenario
	// that sets a tight one must still be able to clean up after itself, so
	// a throttled admin call waits as asked and tries again.
	for attempt := 0; ; attempt++ {
		status, retryAfter, err := a.doOnce(ctx, method, path, in, out)
		if status != http.StatusTooManyRequests || attempt >= 8 {
			return status, err
		}
		select {
		case <-time.After(retryAfter):
		case <-ctx.Done():
			return status, ctx.Err()
		}
	}
}

func (a *api) doOnce(ctx context.Context, method, path string, in, out any) (status int, retryAfter time.Duration, err error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return resp.StatusCode, retryAfterOf(resp), &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: redact.String(string(raw))}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, 0, fmt.Errorf("kurra %s %s: decode: %w", method, path, err)
		}
	}
	return resp.StatusCode, 0, nil
}

// retryAfterOf is how long a throttled response asks to wait: its
// Retry-After seconds, at least one second and at most ten.
func retryAfterOf(resp *http.Response) time.Duration {
	secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	return time.Duration(min(max(secs, 1), 10)) * time.Second
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// Registry is a mirror or hosted registry created through the API.
type Registry struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Ecosystem string `json:"ecosystem"`
}

type bucketRequest struct {
	Bucket         string `json:"bucket"`
	Region         string `json:"region"`
	AuthMode       string `json:"auth_mode"`
	Endpoint       string `json:"endpoint"`
	PublicEndpoint string `json:"public_endpoint"`
	ForcePathStyle bool   `json:"force_path_style"`
	AccessKeyID    string `json:"access_key_id"`
	SecretKey      string `json:"secret_access_key"`
}

func (a *api) tenantID(ctx context.Context) (string, error) {
	var me struct {
		Tenant struct {
			ID string `json:"id"`
		} `json:"tenant"`
	}
	if err := a.do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		return "", err
	}
	if me.Tenant.ID == "" {
		return "", fmt.Errorf("kurra /me returned no tenant")
	}
	return me.Tenant.ID, nil
}

func (a *api) configureBucket(ctx context.Context, tenant string, b bucketRequest) error {
	if err := a.do(ctx, http.MethodPut, "/api/v1/tenants/"+tenant+"/bucket", b, nil); err != nil {
		return err
	}
	var res struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/bucket/test-connection", nil, &res); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("bucket test-connection failed: %s", res.Reason)
	}
	return nil
}

func (a *api) createMirror(ctx context.Context, tenant, ecosystem, slug, upstream string) (Registry, error) {
	var r Registry
	err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/registries", map[string]any{
		"ecosystem":    ecosystem,
		"kind":         "mirror",
		"slug":         slug,
		"display_name": slug,
		"upstream_url": upstream,
	}, &r)
	return r, err
}

func (a *api) createToken(ctx context.Context, tenant, name, role string, permissions, registryIDs []string) (id, plaintext string, err error) {
	body := map[string]any{"name": name, "role": role}
	if len(permissions) > 0 {
		body["permissions"] = permissions
	}
	if len(registryIDs) > 0 {
		body["registry_ids"] = registryIDs
	}
	var out struct {
		ID        string `json:"id"`
		Plaintext string `json:"plaintext"`
	}
	if err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/tokens", body, &out); err != nil {
		return "", "", err
	}
	if out.Plaintext == "" {
		return "", "", fmt.Errorf("kurra returned no token plaintext")
	}
	return out.ID, out.Plaintext, nil
}

func (a *api) revokeToken(ctx context.Context, tenant, id string) error {
	return a.do(ctx, http.MethodDelete, "/api/v1/tenants/"+tenant+"/tokens/"+id, nil, nil)
}
