package stack

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
)

// api is a small client for kurra's admin API, reached from the host over
// the published port.
type api struct {
	base  string
	token string
	http  *http.Client

	ceilingOnce sync.Once
	ceilingName string
	ceilingKeys []string
	ceilingErr  error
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

// createMirror creates a mirror. settings are the ones its adapter needs it
// created with, such as the OCI view of a Helm registry.
func (a *api) createMirror(ctx context.Context, tenant, ecosystem, slug, upstream string, settings map[string]any) (Registry, error) {
	var r Registry
	body := map[string]any{
		"ecosystem":    ecosystem,
		"kind":         "mirror",
		"slug":         slug,
		"display_name": slug,
		"upstream_url": upstream,
	}
	all := map[string]any{}
	if release := distroRelease[ecosystem]; release != "" {
		// Advisories apply to a distro mirror's release only.
		all["osv_release"] = release
	}
	for k, v := range settings {
		all[k] = v
	}
	if len(all) > 0 {
		body["settings"] = all
	}
	err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/registries", body, &r)
	return r, err
}

// ceilingRole is the role bounding every service principal the suite creates:
// a custom role holding all registry permissions where the deployment has
// custom roles, otherwise publisher. The permissions a token holds are
// chosen per token and never exceed it.
func (a *api) ceilingRole(ctx context.Context, tenant string) (role string, keys []string, err error) {
	a.ceilingOnce.Do(func() {
		var perms struct {
			Data []struct {
				Key            string `json:"key"`
				VerbClass      string `json:"verb_class"`
				RegistryScoped bool   `json:"registry_scoped"`
			} `json:"data"`
		}
		if a.ceilingErr = a.do(ctx, http.MethodGet, "/api/v1/permissions", nil, &perms); a.ceilingErr != nil {
			return
		}
		var all, publisher []string
		for _, p := range perms.Data {
			if !p.RegistryScoped {
				continue
			}
			all = append(all, p.Key)
			if p.VerbClass == "pull" || p.VerbClass == "publish" {
				publisher = append(publisher, p.Key)
			}
		}
		const custom = "conformance-registry-all"
		err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/roles", map[string]any{
			"name": custom, "description": "Every registry permission, for the suite's tokens", "permissions": all,
		}, nil)
		if err == nil || StatusOf(err) == http.StatusConflict {
			a.ceilingName, a.ceilingKeys = custom, all
			return
		}
		a.ceilingName, a.ceilingKeys = "publisher", publisher
	})
	return a.ceilingName, a.ceilingKeys, a.ceilingErr
}

// createToken mints a token owned by a new service principal and returns the
// token's id, the principal's id and the plaintext. With no permissions the
// token holds every one the ceiling role grants.
func (a *api) createToken(ctx context.Context, tenant, name string, permissions, registryIDs []string) (id, principalID, plaintext string, err error) {
	role, keys, err := a.ceilingRole(ctx, tenant)
	if err != nil {
		return "", "", "", err
	}
	if len(permissions) == 0 {
		permissions = keys
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", "", "", err
	}
	var sp struct {
		ID string `json:"id"`
	}
	if err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/service-principals",
		map[string]any{"name": name + "-" + hex.EncodeToString(suffix), "role": role}, &sp); err != nil {
		return "", "", "", err
	}
	body := map[string]any{"name": name, "permissions": permissions, "registry_scope": "all"}
	if len(registryIDs) > 0 {
		body["registry_scope"] = "selected"
		body["registry_ids"] = registryIDs
	}
	var out struct {
		ID        string `json:"id"`
		Plaintext string `json:"plaintext"`
	}
	if err := a.do(ctx, http.MethodPost, "/api/v1/tenants/"+tenant+"/service-principals/"+sp.ID+"/tokens", body, &out); err != nil {
		_ = a.deletePrincipal(ctx, tenant, sp.ID)
		return "", "", "", err
	}
	if out.Plaintext == "" {
		return "", "", "", fmt.Errorf("kurra returned no token plaintext")
	}
	return out.ID, sp.ID, out.Plaintext, nil
}

// deletePrincipal deletes a service principal, which revokes its tokens.
func (a *api) deletePrincipal(ctx context.Context, tenant, id string) error {
	return a.do(ctx, http.MethodDelete, "/api/v1/tenants/"+tenant+"/service-principals/"+id, nil, nil)
}

func (a *api) revokeToken(ctx context.Context, tenant, principalID, id string) error {
	return a.do(ctx, http.MethodDelete, "/api/v1/tenants/"+tenant+"/service-principals/"+principalID+"/tokens/"+id, nil, nil)
}
