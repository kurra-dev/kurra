// Package stack builds the environment scenarios run in: kurra with its
// Postgres and object store, a fixture upstream, a canary, and a storage
// proxy, wired onto Docker networks so a client can reach only kurra (and
// the storage host kurra redirects it to).
//
//	client-net   (internal)  clients, kurra, canary, storage proxy
//	upstream-net (internal)  kurra, fixture upstream
//	backend-net  (bridge)    kurra, postgres, rustfs, storage proxy
//	control-net  (bridge)    fixture, canary and storage-proxy control ports
//
// A Stack is long-lived and serves one scenario at a time; BeginScope and
// EndScope reset what a scenario can change so the next one starts clean.
package stack

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/pki"
	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

const (
	// KurraHost is the name clients use for kurra on the client network.
	KurraHost = "kurra.conf.test"
	// KurraPort is kurra's TLS port.
	KurraPort = "8080"
	// StorageHost is the name clients (and kurra) use for the object store's
	// public endpoint: the logging storage proxy.
	StorageHost = "storage.conf.test"
	// PublicNPMHost is the hostname kurra treats as the public npm registry;
	// on the upstream network it resolves to the fixture.
	PublicNPMHost = "registry.npmjs.org"
	// CAPath is where clients find the CA certificate.
	CAPath = "/etc/conformance/ca.pem"
	// RegistryBaseDomain and RegistryPort are where kurra serves the registries
	// that are addressed by hostname (<slug>.RegistryBaseDomain).
	RegistryBaseDomain = "reg.conf.test"
	RegistryPort       = "8443"

	labelKey = "kurra-conformance"

	// settingsCacheTTL is how long kurra caches tenant settings in the stack.
	settingsCacheTTL = time.Second
	// fixtureHosts is how many distinct upstream host names the fixture
	// answers to, so scenarios sharing a stack never share kurra's
	// per-upstream backoff state.
	fixtureHosts = 128

	defaultKurraImage   = "kurra-conformance:dev"
	defaultFixtureImage = "kurra-conformance-fixture:dev"
	postgresImage       = "postgres:16"
	rustfsImage         = "rustfs/rustfs:latest"
	awsCLIImage         = "amazon/aws-cli:2.36.44"
)

// kurraSources are the paths deploy/Dockerfile builds from; a change to any
// of them rebuilds the kurra image.
var kurraSources = []string{"cmd", "internal", "enterprise", "docs/openapi", "web/embed.go", "web/dist-app", "go.mod", "go.sum", "deploy/Dockerfile"}

// Options configures a Stack.
type Options struct {
	// Profile selects the kurra build and configuration.
	Profile Profile
	// KurraImage is used as is when set; otherwise the image is built from
	// the working tree.
	KurraImage string
	// Keep leaves containers and networks running after Close.
	Keep bool
	// CanaryHosts are real registry hostnames the canary impersonates.
	CanaryHosts []string
	// Logf receives progress messages.
	Logf func(format string, args ...any)
}

// Stack is one running environment.
type Stack struct {
	opts Options
	Name string

	CA *pki.CA

	// ClientNetwork is the name clients must join; it has no egress.
	ClientNetwork string
	upstreamNet   string
	backendNet    string
	controlNet    string
	networks      []*testcontainers.DockerNetwork

	mu         sync.Mutex
	containers []testcontainers.Container
	clientN    int

	kurra    testcontainers.Container
	postgres testcontainers.Container
	fixture  testcontainers.Container
	canary   testcontainers.Container
	storage  testcontainers.Container

	// KurraURL is kurra's address from the host; InternalURL is the one
	// clients use.
	KurraURL    string
	InternalURL string
	TenantID    string

	// kurraClientIP is kurra's address on the client network.
	kurraClientIP string

	api    *api
	fixCtl *fixture.Control
	canCtl *fixture.Control
	stoCtl *fixture.Control
	logs   *kurraLogs

	// Per-scope state, reset by BeginScope.
	Trace   *trace.Trace
	scope   *Scope
	scopeN  int
	fixSeen int
	canSeen int
	stoSeen int
	syncN   int
	denied  bool
	// settingsDirty is set when a scope changed tenant settings, so the
	// next scope resets them.
	settingsDirty bool

	// owner acts as an organization owner; see orgOwner.
	ownerMu   sync.Mutex
	owner     *api
	ownerUser string
}

// Profile returns the stack's profile.
func (s *Stack) Profile() Profile { return s.opts.Profile }

// Fixture returns the control handle for the fixture upstream.
func (s *Stack) Fixture() *fixture.Control { return s.fixCtl }

// Canary returns the control handle for the canary.
func (s *Stack) Canary() *fixture.Control { return s.canCtl }

// Storage returns the control handle for the storage proxy.
func (s *Stack) Storage() *fixture.Control { return s.stoCtl }

func (s *Stack) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

// Start brings up the whole environment. On error everything started so far
// is torn down.
func Start(ctx context.Context, opts Options) (*Stack, error) {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	if opts.Profile.Name == "" {
		opts.Profile = Profiles[0]
	}
	if opts.Profile.PublicUpstream {
		var hosts []string
		for _, h := range opts.CanaryHosts {
			if h != opts.Profile.PublicHostName() {
				hosts = append(hosts, h)
			}
		}
		opts.CanaryHosts = hosts
	}
	s := &Stack{opts: opts, Name: "conf-" + hex.EncodeToString(rnd[:]), Trace: &trace.Trace{}}
	s.ClientNetwork = s.Name + "-client"
	s.upstreamNet = s.Name + "-upstream"
	s.backendNet = s.Name + "-backend"
	s.controlNet = s.Name + "-control"
	s.InternalURL = "https://" + KurraHost + ":" + KurraPort

	if err := s.start(ctx); err != nil {
		s.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return s, nil
}

func (s *Stack) start(ctx context.Context) error {
	root, err := repoRoot(ctx)
	if err != nil {
		return err
	}
	confDir := filepath.Join(root, "tests", "conformance")
	fixtureImage := defaultFixtureImage
	if err := ensureImage(ctx, fixtureImage, confDir, filepath.Join(confDir, "images", "fixture", "Dockerfile"),
		func(ctx context.Context) (string, error) { return repoRev(ctx, confDir, ".") }); err != nil {
		return err
	}
	kurraImg, err := kurraImage(ctx, s.opts.Profile, s.opts.KurraImage)
	if err != nil {
		return err
	}
	var license []byte
	if s.opts.Profile.Enterprise {
		if license, err = mintLicense(ctx, root); err != nil {
			return err
		}
	}

	if s.CA, err = pki.NewCA("kurra conformance " + s.Name); err != nil {
		return err
	}
	issue := func(cn string, names ...string) *pki.Leaf {
		if err != nil {
			return nil
		}
		var l *pki.Leaf
		l, err = s.CA.Issue(cn, names...)
		return l
	}
	kurraNames := []string{KurraHost, "localhost", "127.0.0.1"}
	if s.opts.Profile.HostRegistries {
		kurraNames = append(kurraNames, "*."+RegistryBaseDomain)
	}
	kurraLeaf := issue("kurra", kurraNames...)
	canaryLeaf := issue("canary", s.opts.CanaryHosts...)
	storageLeaf := issue("storage", StorageHost)
	upstreamLeaf := issue("upstream", s.opts.Profile.PublicHostName(), fixture.DepsDevHost)
	if err != nil {
		return err
	}

	for _, n := range []struct {
		name     string
		internal bool
	}{{s.backendNet, false}, {s.controlNet, false}, {s.upstreamNet, true}, {s.ClientNetwork, true}} {
		nw, err := s.network(ctx, n.name, n.internal)
		if err != nil {
			return err
		}
		s.networks = append(s.networks, nw)
	}

	err = parallel(
		func() (err error) { s.postgres, err = s.startPostgres(ctx); return },
		func() error { _, err := s.startRustFS(ctx); return err },
		func() (err error) { s.fixture, err = s.startFixture(ctx, fixtureImage, upstreamLeaf); return },
		func() (err error) { s.canary, err = s.startCanary(ctx, fixtureImage, canaryLeaf); return },
		func() (err error) { s.storage, err = s.startStorage(ctx, fixtureImage, storageLeaf); return },
	)
	if err != nil {
		return err
	}

	s.logs = newKurraLogs(s.Trace)
	if s.kurra, err = s.startKurra(ctx, kurraImg, kurraLeaf, license); err != nil {
		return err
	}
	return s.provision(ctx)
}

func repoRoot(ctx context.Context) (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return gitOut(ctx, wd, "rev-parse", "--show-toplevel")
}

func (s *Stack) network(ctx context.Context, name string, internal bool) (*testcontainers.DockerNetwork, error) {
	//nolint:staticcheck // GenericNetwork is the API that accepts a fixed name.
	n, err := testcontainers.GenericNetwork(ctx, testcontainers.GenericNetworkRequest{
		NetworkRequest: testcontainers.NetworkRequest{
			Name:     name,
			Driver:   "bridge",
			Internal: internal,
			Labels:   map[string]string{labelKey: s.Name},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create network %s: %w", name, err)
	}
	return n.(*testcontainers.DockerNetwork), nil
}

func (s *Stack) run(ctx context.Context, name string, req testcontainers.ContainerRequest) (testcontainers.Container, error) {
	req.Name = s.Name + "-" + name
	if req.Labels == nil {
		req.Labels = map[string]string{}
	}
	req.Labels[labelKey] = s.Name
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	if c != nil {
		s.mu.Lock()
		s.containers = append(s.containers, c)
		s.mu.Unlock()
	}
	if err != nil {
		return c, fmt.Errorf("start %s: %w", name, err)
	}
	return c, nil
}

func (s *Stack) startPostgres(ctx context.Context) (testcontainers.Container, error) {
	return s.run(ctx, "postgres", testcontainers.ContainerRequest{
		Image:          postgresImage,
		Env:            map[string]string{"POSTGRES_USER": "kurra", "POSTGRES_PASSWORD": "kurra", "POSTGRES_DB": "kurra"},
		Networks:       []string{s.backendNet},
		NetworkAliases: map[string][]string{s.backendNet: {"postgres"}},
		WaitingFor:     wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(90 * time.Second),
	})
}

func (s *Stack) startRustFS(ctx context.Context) (testcontainers.Container, error) {
	c, err := s.run(ctx, "rustfs", testcontainers.ContainerRequest{
		Image:          rustfsImage,
		Env:            map[string]string{"RUSTFS_ACCESS_KEY": "kurra", "RUSTFS_SECRET_KEY": "kurra123"},
		Networks:       []string{s.backendNet},
		NetworkAliases: map[string][]string{s.backendNet: {"rustfs"}},
		WaitingFor:     wait.ForHTTP("/health").WithPort("9000/tcp").WithStartupTimeout(90 * time.Second),
	})
	if err != nil {
		return c, err
	}
	// One-shot bucket creation: the suite's tenant's, and a second tenant's.
	mb := "aws --endpoint-url http://rustfs:9000 --region us-east-1 s3 mb s3://"
	_, err = s.run(ctx, "mkbucket", testcontainers.ContainerRequest{
		Image:      awsCLIImage,
		Entrypoint: []string{"sh", "-c"},
		Cmd:        []string{mb + conformanceBucket.Bucket + " && " + mb + otherBucket.Bucket},
		Env:        map[string]string{"AWS_ACCESS_KEY_ID": "kurra", "AWS_SECRET_ACCESS_KEY": "kurra123"},
		Networks:   []string{s.backendNet},
		WaitingFor: wait.ForExit().WithExitTimeout(60 * time.Second),
	})
	return c, err
}

func tlsFiles(leaf *pki.Leaf) []testcontainers.ContainerFile {
	return []testcontainers.ContainerFile{
		{Reader: bytes.NewReader(leaf.CertPEM), ContainerFilePath: "/tls/cert.pem", FileMode: 0o644},
		{Reader: bytes.NewReader(leaf.KeyPEM), ContainerFilePath: "/tls/key.pem", FileMode: 0o644},
	}
}

var pingReady = wait.ForHTTP("/__ping").WithPort("8080/tcp").WithStatusCodeMatcher(func(c int) bool { return c == 204 })

func (s *Stack) control(ctx context.Context, c testcontainers.Container) (*fixture.Control, error) {
	ep, err := c.PortEndpoint(ctx, "8080/tcp", "http")
	if err != nil {
		return nil, err
	}
	return fixture.NewControl(ep), nil
}

// startFixture runs the fixture upstream. Besides "fixture" and one name per
// scope slot, it answers to the public npm hostname on the upstream network
// (over TLS), so a mirror can be pointed at "the real registry".
func (s *Stack) startFixture(ctx context.Context, image string, leaf *pki.Leaf) (testcontainers.Container, error) {
	aliases := []string{"fixture", fixture.DepsDevHost}
	if s.opts.Profile.PublicUpstream {
		aliases = append(aliases, s.opts.Profile.PublicHostName())
	}
	for i := range fixtureHosts {
		aliases = append(aliases, fixtureHost(i))
	}
	mode := s.opts.Profile.Fixture
	if mode == "" {
		mode = "npm"
	}
	c, err := s.run(ctx, "fixture", testcontainers.ContainerRequest{
		Image:          image,
		Cmd:            []string{"-mode", mode, "-listen", ":8080", "-listen-tls", ":443", "-tls-cert", "/tls/cert.pem", "-tls-key", "/tls/key.pem"},
		ExposedPorts:   []string{"8080/tcp"},
		Files:          tlsFiles(leaf),
		Networks:       []string{s.controlNet, s.upstreamNet},
		NetworkAliases: map[string][]string{s.upstreamNet: aliases},
		WaitingFor:     pingReady,
	})
	if err != nil {
		return c, err
	}
	s.fixCtl, err = s.control(ctx, c)
	return c, err
}

func fixtureHost(i int) string { return fmt.Sprintf("fixture-%d", i) }

func (s *Stack) startCanary(ctx context.Context, image string, leaf *pki.Leaf) (testcontainers.Container, error) {
	c, err := s.run(ctx, "canary", testcontainers.ContainerRequest{
		Image:          image,
		Cmd:            []string{"-mode", "canary", "-listen", ":8080", "-listen-tls", ":443", "-tls-cert", "/tls/cert.pem", "-tls-key", "/tls/key.pem"},
		ExposedPorts:   []string{"8080/tcp"},
		Files:          tlsFiles(leaf),
		Networks:       []string{s.controlNet, s.ClientNetwork},
		NetworkAliases: map[string][]string{s.ClientNetwork: s.opts.CanaryHosts},
		WaitingFor:     pingReady,
	})
	if err != nil {
		return c, err
	}
	s.canCtl, err = s.control(ctx, c)
	return c, err
}

// startStorage runs the logging proxy in front of the object store. Clients
// and kurra both reach the store through it at StorageHost.
func (s *Stack) startStorage(ctx context.Context, image string, leaf *pki.Leaf) (testcontainers.Container, error) {
	c, err := s.run(ctx, "storage", testcontainers.ContainerRequest{
		Image:        image,
		Cmd:          []string{"-mode", "storage", "-target", "http://rustfs:9000", "-listen", ":8080", "-listen-tls", ":443", "-tls-cert", "/tls/cert.pem", "-tls-key", "/tls/key.pem"},
		ExposedPorts: []string{"8080/tcp"},
		Files:        tlsFiles(leaf),
		Networks:     []string{s.controlNet, s.ClientNetwork, s.backendNet},
		NetworkAliases: map[string][]string{
			s.ClientNetwork: {StorageHost},
			s.backendNet:    {StorageHost},
		},
		WaitingFor: pingReady,
	})
	if err != nil {
		return c, err
	}
	s.stoCtl, err = s.control(ctx, c)
	return c, err
}

func (s *Stack) startKurra(ctx context.Context, image string, leaf *pki.Leaf, license []byte) (testcontainers.Container, error) {
	env := map[string]string{
		"KURRA_ADDR":                         ":" + KurraPort,
		"KURRA_DATABASE_URL":                 "postgres://kurra:kurra@postgres:5432/kurra?sslmode=disable",
		"KURRA_TLS_CERT_FILE":                "/certs/cert.pem",
		"KURRA_TLS_KEY_FILE":                 "/certs/key.pem",
		"KURRA_BASE_URL":                     s.InternalURL,
		"KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT":   "true",
		"KURRA_ALLOW_PRIVATE_UPSTREAMS":      "true",
		"KURRA_CREDENTIAL_ENCRYPTION_KEY":    "kurra-conformance-local-only-key",
		"KURRA_TENANT_RATE_LIMIT":            "2000",
		"KURRA_TENANT_RATE_BURST":            "4000",
		"KURRA_TENANT_CONCURRENCY_LIMIT":     "200",
		"KURRA_UPSTREAM_RATE_LIMIT":          "1000",
		"KURRA_UPSTREAM_RATE_BURST":          "2000",
		"KURRA_UPSTREAM_METADATA_RATE_LIMIT": "1000",
		"KURRA_UPSTREAM_METADATA_RATE_BURST": "2000",
		"KURRA_BOOTSTRAP_TOKEN_FILE":         "/tmp/bootstrap-token",
		"KURRA_SETTINGS_CACHE_TTL":           settingsCacheTTL.String(),
		// Suites fan out far past the production in-flight caps.
		"KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST":   "1000",
		"KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT": "1000",
		"KURRA_UPSTREAM_QUEUE_WAIT":              "30s",
		// Scenarios change what the fixture answers and expect the next
		// metadata request to see it.
		"KURRA_METADATA_FRESHNESS": "0",
		// kurra must trust the stack's CA to reach the storage proxy and the
		// fixture's stand-in for the public npm registry over TLS.
		"SSL_CERT_DIR": "/etc/ssl/certs:/cacerts",
	}
	files := []testcontainers.ContainerFile{
		{Reader: bytes.NewReader(leaf.CertPEM), ContainerFilePath: "/certs/cert.pem", FileMode: 0o644},
		{Reader: bytes.NewReader(leaf.KeyPEM), ContainerFilePath: "/certs/key.pem", FileMode: 0o644},
		{Reader: bytes.NewReader(s.CA.PEM), ContainerFilePath: "/cacerts/ca.pem", FileMode: 0o644},
	}
	if len(license) > 0 {
		files = append(files, testcontainers.ContainerFile{Reader: bytes.NewReader(license), ContainerFilePath: "/dev-license/license", FileMode: 0o644})
		env["KURRA_LICENSE_FILE"] = "/dev-license/license"
	}
	if s.opts.Profile.HostRegistries {
		env["KURRA_REGISTRY_BASE_DOMAIN"] = RegistryBaseDomain
		env["KURRA_REGISTRY_LISTEN_ADDR"] = ":" + RegistryPort
		env["KURRA_REGISTRY_TLS_CERT_FILE"] = "/certs/cert.pem"
		env["KURRA_REGISTRY_TLS_KEY_FILE"] = "/certs/key.pem"
	}
	for k, v := range s.opts.Profile.Env {
		env[k] = v
	}
	c, err := s.run(ctx, "kurra", testcontainers.ContainerRequest{
		Image:        image,
		Env:          env,
		ExposedPorts: []string{KurraPort + "/tcp"},
		Files:        files,
		Networks:     []string{s.backendNet, s.upstreamNet, s.ClientNetwork},
		NetworkAliases: map[string][]string{
			s.ClientNetwork: {KurraHost},
		},
		LogConsumerCfg: &testcontainers.LogConsumerConfig{Consumers: []testcontainers.LogConsumer{s.logs}},
		WaitingFor: wait.ForHTTP("/healthz").WithPort(KurraPort+"/tcp").
			WithTLS(true, &tls.Config{InsecureSkipVerify: true}). //nolint:gosec // readiness probe only
			WithStartupTimeout(120 * time.Second),
	})
	if err != nil {
		return c, err
	}
	if s.KurraURL, err = c.PortEndpoint(ctx, KurraPort+"/tcp", "https"); err != nil {
		return c, err
	}
	s.kurraClientIP, err = docker(ctx, "inspect", "-f",
		fmt.Sprintf(`{{(index .NetworkSettings.Networks %q).IPAddress}}`, s.ClientNetwork), c.GetContainerID())
	return c, err
}

// provision bootstraps the admin credential and the tenant bucket.
func (s *Stack) provision(ctx context.Context) error {
	r, err := s.kurra.CopyFileFromContainer(ctx, "/tmp/bootstrap-token")
	if err != nil {
		return fmt.Errorf("read bootstrap token: %w", err)
	}
	defer func() { _ = r.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		return err
	}
	admin := strings.TrimSpace(buf.String())
	redact.Register(admin)

	s.api = newAPI(s.KurraURL, s.CA.Pool())
	s.api.token = admin
	if s.TenantID, err = s.api.tenantID(ctx); err != nil {
		return err
	}
	return s.api.configureBucket(ctx, s.TenantID, conformanceBucket)
}

// KurraClientIP is kurra's address on the client network, which the names of
// the registries addressed by hostname resolve to.
func (s *Stack) KurraClientIP() string { return s.kurraClientIP }

// ClientFile is a file placed in a client container before it starts.
type ClientFile struct {
	Path    string
	Content []byte
	Mode    int64
}

// NewClient starts an ephemeral client container that idles until commands
// are exec'd into it. It joins only the client network, and gets the CA
// certificate at CAPath. The returned id is for `docker exec`.
//
// hosts are names the client resolves to kurra, for the registries addressed
// by hostname.
func (s *Stack) NewClient(ctx context.Context, image string, env map[string]string, files []ClientFile, hosts []string) (id string, closeFn func(context.Context), err error) {
	s.mu.Lock()
	s.clientN++
	name := fmt.Sprintf("client-%d", s.clientN)
	s.mu.Unlock()

	var extra []string
	for _, h := range hosts {
		extra = append(extra, h+":"+s.kurraClientIP)
	}
	cf := []testcontainers.ContainerFile{{Reader: bytes.NewReader(s.CA.PEM), ContainerFilePath: CAPath, FileMode: 0o644}}
	for _, f := range files {
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		cf = append(cf, testcontainers.ContainerFile{Reader: bytes.NewReader(f.Content), ContainerFilePath: f.Path, FileMode: mode})
	}
	c, err := s.run(ctx, name, testcontainers.ContainerRequest{
		Image:      image,
		Entrypoint: []string{"sleep", "infinity"},
		Env:        env,
		Files:      cf,
		Networks:   []string{s.ClientNetwork},
		ExtraHosts: extra, //nolint:staticcheck // the replacement is a type testcontainers does not export
	})
	if err != nil {
		return "", nil, err
	}
	closeFn = func(ctx context.Context) {
		if s.opts.Keep {
			return
		}
		s.mu.Lock()
		for i, x := range s.containers {
			if x == c {
				s.containers = append(s.containers[:i], s.containers[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
		_ = testcontainers.TerminateContainer(c, testcontainers.StopTimeout(time.Second))
	}
	return c.GetContainerID(), closeFn, nil
}

// ContainerLog returns a named container's log, redacted.
func (s *Stack) ContainerLog(ctx context.Context, name string) string {
	var c testcontainers.Container
	switch name {
	case "fixture":
		c = s.fixture
	case "canary":
		c = s.canary
	case "storage":
		c = s.storage
	case "kurra":
		return s.KurraLog()
	}
	if c == nil {
		return ""
	}
	r, err := c.Logs(ctx)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return redact.String(buf.String())
}

// Close removes containers and networks, unless Keep is set.
func (s *Stack) Close(ctx context.Context) {
	if s.opts.Keep {
		s.logf("keeping stack %s (containers and networks labelled %s=%s)", s.Name, labelKey, s.Name)
		return
	}
	s.mu.Lock()
	cs := s.containers
	s.containers = nil
	s.mu.Unlock()
	for i := len(cs) - 1; i >= 0; i-- {
		if err := testcontainers.TerminateContainer(cs[i], testcontainers.StopTimeout(2*time.Second)); err != nil {
			s.logf("terminate container: %v", err)
		}
	}
	for i := len(s.networks) - 1; i >= 0; i-- {
		if err := s.networks[i].Remove(ctx); err != nil {
			s.logf("remove network: %v", err)
		}
	}
	s.networks = nil
}

func parallel(fns ...func() error) error {
	errs := make(chan error, len(fns))
	for _, fn := range fns {
		go func() { errs <- fn() }()
	}
	var first error
	for range fns {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	return first
}
