// Package setup creates the validation's tenants, principals, tokens,
// upstream credentials, buckets and mirrors in a kind deployment of kurra.
//
// An unlicensed deployment refuses a third tenant through the API, and the
// bootstrap token cannot create tenants at all, so the tenants and one admin
// token each are written through kurra's own stores, as cmd/devseed does;
// nothing at runtime enforces the tenant ceiling. Everything else goes
// through the admin API with those tokens.
package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/kurra-dev/kurra/internal/auth"
	authpg "github.com/kurra-dev/kurra/internal/auth/postgres"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

// Tenants are the validation's tenants, in the order they are made.
var Tenants = []string{"CI", "CI2", "DEV", "MID", "DORMANT"}

// Fake upstream hosts, as kurra reaches them.
const (
	FakeOCIA = "http://oci-a.kindfq.svc.cluster.local"
	FakeOCIB = "http://oci-b.kindfq.svc.cluster.local"
	FakeHub  = "http://hub.kindfq.svc.cluster.local"
	FakeNpm  = "http://npm.kindfq.svc.cluster.local"
)

// Options are the setup's inputs.
type Options struct {
	Edition string
	// DatabaseURL reaches the deployment's database (through a port
	// forward); APIURL kurra's main listener; S3URL rustfs.
	DatabaseURL string
	APIURL      string
	S3URL       string
	// RustfsInCluster is the bucket endpoint kurra uses.
	RustfsInCluster string
	BaseDomain      string
	MainHost        string
	// SPTokens is how many tokens each tenant's service principal gets.
	SPTokens int
	// Previous is the last setup of this database, reused where it still
	// works.
	Previous *scenario.Setup
}

func slugOf(tenant string) string { return "kfq-" + strings.ToLower(tenant) }

// Run creates whatever is missing and returns the setup.
func Run(ctx context.Context, o Options) (*scenario.Setup, error) {
	if o.SPTokens <= 0 {
		o.SPTokens = 32
	}
	database, err := db.Connect(ctx, o.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	defer func() { _ = database.Close() }()
	rb := rbacpg.New(database)
	ts := tenancypg.New(database, rb)
	toks := authpg.New(database, rb)
	def, err := ts.GetTenantBySlug(ctx, "default")
	if err != nil {
		return nil, fmt.Errorf("the deployment's default tenant (has kurra started on this database?): %w", err)
	}
	api := &client{base: o.APIURL, http: &http.Client{Timeout: 60 * time.Second}}
	out := &scenario.Setup{BaseDomain: o.BaseDomain, MainHost: o.MainHost, Edition: o.Edition, Tenants: map[string]scenario.TenantSetup{}}
	for _, name := range Tenants {
		ten, err := ensureTenant(ctx, ts, def.OrganizationID, name)
		if err != nil {
			return nil, err
		}
		var prev scenario.TenantSetup
		if o.Previous != nil {
			prev = o.Previous.Tenants[name]
		}
		admin := prev.AdminToken
		if prev.ID != ten.ID || !api.works(ctx, admin) {
			tok, err := toks.CreateTokenWithExpiry(ctx, ten.ID, auth.BootstrapTokenName, tenancy.RoleAdmin, "", time.Now().Add(30*24*time.Hour))
			if err != nil {
				return nil, fmt.Errorf("admin token for %s: %w", name, err)
			}
			admin = tok.Plaintext
			prev = scenario.TenantSetup{}
		}
		tset := scenario.TenantSetup{ID: ten.ID, AdminToken: admin, Principals: map[string][]string{}, Mirrors: map[string]scenario.Mirror{}, Credential: slugOf(name)}
		ta := api.as(admin)
		if err := setBucket(ctx, ta, o, ten.ID, name); err != nil {
			return nil, err
		}
		if err := setMirrors(ctx, ta, &tset, ten.ID, name); err != nil {
			return nil, err
		}
		userToks := prev.Principals["user"]
		if len(userToks) == 0 || !api.works(ctx, userToks[0]) {
			t, err := userToken(ctx, ts, toks, def.OrganizationID, ten.ID, name)
			if err != nil {
				return nil, err
			}
			userToks = []string{t}
		}
		tset.Principals["user"] = userToks
		spToks := prev.Principals["sp"]
		if len(spToks) < o.SPTokens || !api.works(ctx, spToks[0]) {
			if spToks, err = mintSP(ctx, ta, ten.ID, name, o.SPTokens); err != nil {
				return nil, err
			}
		}
		tset.Principals["sp"] = spToks
		out.Tenants[name] = tset
		log.Printf("setup: tenant %s (%s): %d sp tokens, mirrors %v", name, ten.ID, len(spToks), mirrorSlugs(tset.Mirrors))
	}
	return out, nil
}

func mirrorSlugs(m map[string]scenario.Mirror) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v.Slug)
	}
	return out
}

func ensureTenant(ctx context.Context, ts *tenancypg.Store, orgID, name string) (tenancy.Tenant, error) {
	t, err := ts.GetTenantBySlug(ctx, slugOf(name))
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, tenancy.ErrNotFound) {
		return tenancy.Tenant{}, err
	}
	t, err = ts.CreateTenant(ctx, orgID, name, slugOf(name))
	if err != nil {
		return tenancy.Tenant{}, fmt.Errorf("create tenant %s: %w", name, err)
	}
	return t, nil
}

// userToken mints a reader token for a user of its own in the tenant, so
// the user is a principal apart from the service principal.
func userToken(ctx context.Context, ts *tenancypg.Store, toks *authpg.Store, orgID, tenantID, name string) (string, error) {
	email := slugOf(name) + "-user@kindfq.test"
	u, err := ts.GetUserByEmail(ctx, orgID, email)
	if errors.Is(err, tenancy.ErrNotFound) {
		u, err = ts.CreateUser(ctx, orgID, email)
	}
	if err != nil {
		return "", fmt.Errorf("user for %s: %w", name, err)
	}
	if _, err := ts.AddMembership(ctx, u.ID, tenantID, tenancy.RoleReader); err != nil && !strings.Contains(err.Error(), "already") && !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		return "", fmt.Errorf("membership for %s: %w", name, err)
	}
	tok, err := toks.CreateToken(ctx, tenantID, "kfq-user", tenancy.RoleReader, u.ID)
	if err != nil {
		return "", fmt.Errorf("user token for %s: %w", name, err)
	}
	return tok.Plaintext, nil
}

// --- the admin API ------------------------------------------------------

type client struct {
	base, token string
	http        *http.Client
}

func (c *client) as(token string) *client { cc := *c; cc.token = token; return &cc }

// works reports whether token is accepted.
func (c *client) works(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	return c.as(token).do(ctx, http.MethodGet, "/api/v1/me", nil, nil) == nil
}

type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string { return fmt.Sprintf("status %d: %s", e.status, e.body) }

func (c *client) do(ctx context.Context, method, path string, body, into any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return &apiError{resp.StatusCode, strings.TrimSpace(string(b))}
	}
	if into != nil && len(b) > 0 {
		return json.Unmarshal(b, into)
	}
	return nil
}

// Do calls the admin API as token; for the runner's tenant settings.
func Do(ctx context.Context, base, token, method, path string, body, into any) error {
	return (&client{base: base, token: token, http: &http.Client{Timeout: 60 * time.Second}}).do(ctx, method, path, body, into)
}

func setBucket(ctx context.Context, c *client, o Options, tenantID, name string) error {
	bucket := "kfq-" + o.Edition + "-" + strings.ToLower(name)
	if err := ensureS3Bucket(ctx, o.S3URL, bucket); err != nil {
		return fmt.Errorf("bucket %s: %w", bucket, err)
	}
	err := c.do(ctx, http.MethodPut, "/api/v1/tenants/"+tenantID+"/bucket", map[string]any{
		"bucket": bucket, "region": "us-east-1", "auth_mode": "static", "endpoint": o.RustfsInCluster,
		"force_path_style": true, "access_key_id": "kurra", "secret_access_key": "kurra123",
	}, nil)
	if err != nil {
		return fmt.Errorf("register bucket %s for %s: %w", bucket, name, err)
	}
	return nil
}

// S3Client is a client for rustfs through a port forward.
func S3Client(url string) *s3.Client {
	return s3.New(s3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(url),
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider("kurra", "kurra123", ""),
	})
}

func ensureS3Bucket(ctx context.Context, url, bucket string) error {
	c := S3Client(url)
	if _, err := c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)}); err == nil {
		return nil
	}
	_, err := c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	var owned *s3types.BucketAlreadyOwnedByYou
	if errors.As(err, &owned) {
		return nil
	}
	return err
}

// Purge deletes every object in the validation's buckets for edition, and
// reports how many it deleted.
func Purge(ctx context.Context, url, edition string) (int, error) {
	c := S3Client(url)
	n := 0
	for _, name := range Tenants {
		name := "kfq-" + edition + "-" + strings.ToLower(name)
		var token *string
		for {
			page, err := c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(name), ContinuationToken: token})
			if err != nil {
				var nb *s3types.NoSuchBucket
				if errors.As(err, &nb) {
					break
				}
				return n, err
			}
			var ids []s3types.ObjectIdentifier
			for _, obj := range page.Contents {
				// The tenant's bucket marker stays, or kurra would refuse the
				// bucket as another tenant's.
				if aws.ToString(obj.Key) == bucket.MarkerKey {
					continue
				}
				ids = append(ids, s3types.ObjectIdentifier{Key: obj.Key})
			}
			if len(ids) > 0 {
				if _, err := c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(name), Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)}}); err != nil {
					return n, err
				}
				n += len(ids)
			}
			if !aws.ToBool(page.IsTruncated) {
				break
			}
			token = page.NextContinuationToken
		}
	}
	return n, nil
}

type registry struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Ecosystem string `json:"ecosystem"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Upstream  string `json:"upstream_url"`
}

type listed[T any] struct {
	Data []T `json:"data"`
}

// setMirrors removes the tenant's default mirrors (a removed default is
// never seeded again) and makes its credential and four mirrors: Docker
// mirrors of oci-a and oci-b with the credential, an anonymous Docker mirror
// of the Hub-like host, and an npm mirror with the credential.
func setMirrors(ctx context.Context, c *client, t *scenario.TenantSetup, tenantID, name string) error {
	base := "/api/v1/tenants/" + tenantID
	var regs listed[registry]
	if err := c.do(ctx, http.MethodGet, base+"/registries?kind=mirror&limit=200", nil, &regs); err != nil {
		return fmt.Errorf("list mirrors of %s: %w", name, err)
	}
	have := map[string]registry{}
	for _, r := range regs.Data {
		if strings.HasPrefix(r.Slug, "kfq-") {
			have[r.Slug] = r
			continue
		}
		if err := c.do(ctx, http.MethodDelete, base+"/registries/"+r.ID, nil, nil); err != nil {
			return fmt.Errorf("remove default mirror %s of %s: %w", r.Slug, name, err)
		}
	}
	credID, err := ensureCredential(ctx, c, base, t.Credential)
	if err != nil {
		return fmt.Errorf("upstream credential of %s: %w", name, err)
	}
	for _, m := range []struct {
		key, eco, upstream string
		cred               bool
	}{
		{"oci-a", "docker", FakeOCIA, true},
		{"oci-b", "docker", FakeOCIB, true},
		{"hub", "docker", FakeHub, false},
		{"npm", "npm", FakeNpm, true},
	} {
		slug := slugOf(name) + "-" + m.key
		r, ok := have[slug]
		if !ok {
			body := map[string]any{"ecosystem": m.eco, "kind": "mirror", "slug": slug, "display_name": name + " " + m.key, "upstream_url": m.upstream}
			if m.cred {
				body["upstream_credential_id"] = credID
			}
			if err := c.do(ctx, http.MethodPost, base+"/registries", body, &r); err != nil {
				return fmt.Errorf("create mirror %s: %w", slug, err)
			}
		}
		t.Mirrors[m.key] = scenario.Mirror{ID: r.ID, Slug: slug, Ecosystem: m.eco, Upstream: m.upstream}
	}
	return nil
}

func ensureCredential(ctx context.Context, c *client, base, user string) (string, error) {
	var creds listed[struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]
	if err := c.do(ctx, http.MethodGet, base+"/upstream-credentials?limit=200", nil, &creds); err != nil {
		return "", err
	}
	for _, cr := range creds.Data {
		if cr.Name == "fakeup" {
			return cr.ID, nil
		}
	}
	var out struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, http.MethodPost, base+"/upstream-credentials", map[string]any{
		"name": "fakeup", "scheme": "basic", "username": user, "secret": "kfq-" + user,
		"allowed_upstreams": []string{FakeOCIA, FakeOCIB, FakeNpm},
	}, &out)
	return out.ID, err
}

// mintSP makes the tenant's service principal if missing and mints n pull
// tokens for it; every token is the same principal to kurra.
func mintSP(ctx context.Context, c *client, tenantID, name string, n int) ([]string, error) {
	base := "/api/v1/tenants/" + tenantID + "/service-principals"
	var sps listed[struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]
	if err := c.do(ctx, http.MethodGet, base+"?limit=200", nil, &sps); err != nil {
		return nil, fmt.Errorf("list service principals of %s: %w", name, err)
	}
	id := ""
	for _, sp := range sps.Data {
		if sp.Name == "kfq-runners" {
			id = sp.ID
		}
	}
	if id == "" {
		var sp struct {
			ID string `json:"id"`
		}
		if err := c.do(ctx, http.MethodPost, base, map[string]any{"name": "kfq-runners", "description": "kindfq load generator runners", "role": "reader"}, &sp); err != nil {
			return nil, fmt.Errorf("create service principal of %s: %w", name, err)
		}
		id = sp.ID
	}
	out := make([]string, 0, n)
	for i := range n {
		var tok struct {
			Plaintext string `json:"plaintext"`
		}
		err := c.do(ctx, http.MethodPost, base+"/"+id+"/tokens", map[string]any{
			"name": fmt.Sprintf("runner-%d-%d", time.Now().Unix(), i), "permissions": []string{string(rbac.PermissionOCIPull), string(rbac.PermissionNPMPull)}, "registry_scope": "all", "expires_in_days": 30,
		}, &tok)
		if err != nil {
			return nil, fmt.Errorf("mint service principal token of %s: %w", name, err)
		}
		out = append(out, tok.Plaintext)
	}
	return out, nil
}
