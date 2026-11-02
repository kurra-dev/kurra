// Command kindfq is the host-side half of the kind fair-queuing validation:
// setup creates the tenants and mirrors, run runs one scenario as an
// in-cluster Job while scraping every kurra pod, collect takes one snapshot,
// eval checks a run's pass criteria and purge empties the buckets. The
// deployment it acts on is the one tests/kindfq/kindfq.sh last deployed
// (bin/kindfq/state/deploy.json). See tests/kindfq/README.md.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/collect"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/eval"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/kube"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/setup"
)

type app struct {
	root    string
	state   string
	results string
	dep     result.Deploy
	k       kube.Kubectl
}

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: kindfq setup|run|collect|eval|purge [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root, _ := os.Getwd()
	a := &app{root: root, state: filepath.Join(root, "bin/kindfq/state"), results: envOr("KFQ_RESULTS", filepath.Join(root, "bin/kindfq/results"))}
	var err error
	cmd, args := os.Args[1], os.Args[2:]
	if cmd != "eval" {
		if err := a.loadDeploy(); err != nil {
			log.Fatal(err)
		}
	}
	switch cmd {
	case "setup":
		_, err = a.setup(ctx, args)
	case "run":
		err = a.run(ctx, args)
	case "collect":
		err = a.snapshot(ctx, args)
	case "eval":
		err = a.eval(args)
	case "purge":
		err = a.purge(ctx)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (a *app) loadDeploy() error {
	b, err := os.ReadFile(filepath.Join(a.state, "deploy.json"))
	if err != nil {
		return fmt.Errorf("no deployment recorded (run make kind-fq-deploy first): %w", err)
	}
	if err := json.Unmarshal(b, &a.dep); err != nil {
		return err
	}
	a.k = kube.Kubectl{Kubeconfig: a.dep.Kubeconfig}
	return nil
}

func (a *app) setupPath() string { return filepath.Join(a.state, "setup-"+a.dep.Database+".json") }

// setup creates the tenants and mirrors, reusing what an earlier setup of
// this database made.
func (a *app) setup(ctx context.Context, args []string) (*scenario.Setup, error) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	spTokens := fs.Int("sp-tokens", 64, "tokens per service principal")
	_ = fs.Parse(args)
	var prev *scenario.Setup
	if b, err := os.ReadFile(a.setupPath()); err == nil {
		prev = &scenario.Setup{}
		if err := json.Unmarshal(b, prev); err != nil {
			prev = nil
		}
	}
	pg, err := a.k.PortForward(ctx, "kurra-deps", "svc/postgres", "5432")
	if err != nil {
		return nil, err
	}
	defer pg.Stop()
	s3, err := a.k.PortForward(ctx, "kurra-deps", "svc/rustfs", "9000")
	if err != nil {
		return nil, err
	}
	defer s3.Stop()
	api, err := a.k.PortForward(ctx, "kurra", "svc/kurra", "80")
	if err != nil {
		return nil, err
	}
	defer api.Stop()
	s, err := setup.Run(ctx, setup.Options{
		Edition:         a.dep.Edition,
		DatabaseURL:     fmt.Sprintf("postgres://kurra:kurra@127.0.0.1:%s/%s?sslmode=disable", pg.Port, a.dep.Database),
		APIURL:          api.URL(),
		S3URL:           s3.URL(),
		RustfsInCluster: "http://rustfs.kurra-deps.svc.cluster.local:9000",
		BaseDomain:      "local.kurra.dev",
		MainHost:        "kurra.local.kurra.dev",
		SPTokens:        *spTokens,
		Previous:        prev,
	})
	if err != nil {
		return nil, err
	}
	if err := writeSecretJSON(a.setupPath(), s); err != nil {
		return nil, err
	}
	log.Printf("setup written to %s", a.setupPath())
	return s, nil
}

func writeSecretJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func (a *app) loadSetup() (*scenario.Setup, error) {
	var s scenario.Setup
	b, err := os.ReadFile(a.setupPath())
	if err != nil {
		return nil, fmt.Errorf("no setup for %s (make kind-fq-deploy runs it): %w", a.dep.Database, err)
	}
	return &s, json.Unmarshal(b, &s)
}

// routingURLs are the main and registry listener URLs for a routing.
func routingURLs(routing string) (string, string, error) {
	switch routing {
	case "haproxy":
		return "http://haproxy.kindfq.svc.cluster.local:8080", "http://haproxy.kindfq.svc.cluster.local:8443", nil
	case "roundrobin":
		return "http://kurra.kurra.svc.cluster.local:80", "http://kurra.kurra.svc.cluster.local:8443", nil
	case "traefik":
		return "https://traefik.traefik.svc.cluster.local:443", "https://traefik.traefik.svc.cluster.local:443", nil
	}
	return "", "", fmt.Errorf("unknown routing %q", routing)
}

func (a *app) checkRequires(sc *scenario.Scenario) error {
	for _, r := range sc.Requires {
		var ok bool
		switch r {
		case "enterprise":
			ok = a.dep.Edition == "enterprise"
		case "oss":
			ok = a.dep.Edition == "oss"
		case "valkey":
			ok = a.dep.Valkey
		case "devquota":
			ok = a.dep.DevQuota
		case "fq_off":
			ok = a.dep.FairQueuing == "off"
		case "head":
			ok = a.dep.Image == "head"
		default:
			return fmt.Errorf("scenario requires unknown %q", r)
		}
		if !ok {
			return fmt.Errorf("scenario %s requires %q, but the deployment is %s/%s (valkey %v, devquota %v, fq %s)", sc.Name, r, a.dep.Edition, a.dep.Image, a.dep.Valkey, a.dep.DevQuota, a.dep.FairQueuing)
		}
	}
	return nil
}

var unsafeRun = regexp.MustCompile(`[^a-z0-9-]+`)

func (a *app) run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	scPath := fs.String("scenario", "", "scenario file")
	routing := fs.String("routing", "", "override the deployed routing")
	interval := fs.Duration("interval", 3*time.Second, "scrape interval")
	purge := fs.Bool("purge", true, "empty the buckets before the run")
	cpu := fs.String("loadgen-cpu", "3", "load generator CPU limit")
	mem := fs.String("loadgen-memory", "1536Mi", "load generator memory limit")
	base := fs.String("base", "", "a BASE run's directory, for the comparisons")
	ref := fs.String("ref", "", "a no-fault reference run's directory, for criterion 6")
	tag := fs.String("tag", "", "a suffix for the run id")
	_ = fs.Parse(args)
	if *scPath == "" {
		return fmt.Errorf("-scenario is required")
	}
	sc, err := scenario.Load(*scPath)
	if err != nil {
		return err
	}
	if err := a.checkRequires(sc); err != nil {
		return err
	}
	sc.Scale(a.dep.Replicas)
	st, err := a.loadSetup()
	if err != nil {
		return err
	}
	if *routing == "" {
		*routing = a.dep.Routing
	}
	mainURL, regURL, err := routingURLs(*routing)
	if err != nil {
		return err
	}
	runID := strings.Trim(unsafeRun.ReplaceAllString(strings.ToLower(fmt.Sprintf("%s-%s-%s-n%d-%s%s-%s", sc.Name, a.dep.Edition, a.dep.Image, a.dep.Replicas, *routing, prefixed(*tag), time.Now().Format("0102-150405"))), "-"), "-")
	if len(runID) > 100 {
		runID = runID[len(runID)-100:]
	}
	dir := filepath.Join(a.results, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	log.Printf("run %s -> %s", runID, dir)
	_ = result.WriteJSON(dir, result.FileScenario, sc)
	dep := a.dep
	dep.Routing = *routing
	_ = result.WriteJSON(dir, result.FileDeploy, dep)
	pub := st.ForLoadgen()
	_ = result.WriteJSON(dir, result.FileSetup, stripTokens(pub))

	proxy, err := a.k.Proxy(ctx)
	if err != nil {
		return err
	}
	defer proxy.Stop()
	fakeAdmin := proxy.URL() + "/api/v1/namespaces/kindfq/services/fakeup-admin:9000/proxy"
	offset, err := clockOffset(ctx, fakeAdmin)
	if err != nil {
		return fmt.Errorf("fake upstream not reachable: %w", err)
	}
	log.Printf("cluster clock offset %s", offset)

	if *purge {
		if err := a.purge(ctx); err != nil {
			log.Printf("purge: %v", err)
		}
	}
	if err := post(ctx, fakeAdmin+"/admin/reset?images=1"); err != nil {
		return fmt.Errorf("reset the fake upstream: %w", err)
	}
	if sc.FreshPods {
		log.Printf("restarting the kurra pods")
		if out, err := a.k.Run(ctx, "-n", "kurra", "rollout", "restart", "deployment/kurra"); err != nil {
			return fmt.Errorf("restart kurra: %w: %s", err, out)
		}
		if out, err := a.k.Run(ctx, "-n", "kurra", "rollout", "status", "deployment/kurra", "--timeout=300s"); err != nil {
			return fmt.Errorf("wait for kurra: %w: %s", err, out)
		}
		// HAProxy finds the new pods by DNS and health checks them first.
		time.Sleep(15 * time.Second)
	}
	if err := a.applyTenantSettings(ctx, st, sc); err != nil {
		return err
	}

	scrapes, err := result.CreateJSONL(filepath.Join(dir, result.FileScrapes))
	if err != nil {
		return err
	}
	node, err := result.CreateJSONL(filepath.Join(dir, result.FileNode))
	if err != nil {
		return err
	}
	col := &collect.Collector{K: a.k, ProxyURL: proxy.URL(), Interval: *interval, Offset: offset, Scrapes: scrapes, Node: node}
	col.SetPhase("before")
	col.Once(ctx)
	time.Sleep(*interval)
	col.Once(ctx)
	col.SetPhase("load")
	cctx, cancel := context.WithCancel(ctx)
	colDone := make(chan struct{})
	go func() { col.Loop(cctx); close(colDone) }()

	jobErr := a.runJob(ctx, runID, sc, pub, mainURL, regURL, *routing, *cpu, *mem, dir)
	col.SetPhase("after")
	// kurra keeps idle upstream connections for minutes; closing them from
	// the fake side lets the leak check compare goroutines with the start.
	if err := post(ctx, fakeAdmin+"/admin/close-idle"); err != nil {
		log.Printf("close idle upstream connections: %v", err)
	}
	// The leak check needs the S3 client's idle connections (90 s) gone too.
	drain := sc.Drain.Duration
	if drain <= 0 {
		drain = 30 * time.Second
		if slices.Contains(sc.Criteria, 8) {
			drain = 105 * time.Second
		}
	}
	log.Printf("load done; scraping %s more", drain)
	select {
	case <-time.After(drain):
	case <-ctx.Done():
	}
	cancel()
	<-colDone
	_ = scrapes.Close()
	_ = node.Close()

	for _, f := range []string{result.FileLoadgen, result.FileRecords} {
		if err := download(ctx, fakeAdmin+"/admin/results/"+runID+"/"+f, filepath.Join(dir, f)); err != nil {
			log.Printf("fetch %s: %v", f, err)
		}
	}
	for path, f := range map[string]string{"/admin/series?since=0": result.FileSeries, "/admin/objects": result.FileObjects, "/admin/events?since_ms=0": result.FileEvents, "/admin/samples?since_ms=0": result.FileSamples} {
		if err := download(ctx, fakeAdmin+path, filepath.Join(dir, f)); err != nil {
			log.Printf("fetch %s: %v", f, err)
		}
	}
	a.saveLogs(ctx, dir, sc)
	if jobErr != nil {
		log.Printf("load generator: %v", jobErr)
	}
	return a.evaluate(dir, *base, *ref)
}

func prefixed(s string) string {
	if s == "" {
		return ""
	}
	return "-" + s
}

func stripTokens(s scenario.Setup) scenario.Setup {
	c := s
	c.Tenants = map[string]scenario.TenantSetup{}
	for k, t := range s.Tenants {
		p := map[string][]string{}
		for kind, toks := range t.Principals {
			p[kind] = make([]string, len(toks))
			for i := range toks {
				p[kind][i] = "redacted"
			}
		}
		t.Principals = p
		c.Tenants[k] = t
	}
	return c
}

func clockOffset(ctx context.Context, fakeAdmin string) (time.Duration, error) {
	before := time.Now()
	var now struct {
		NowMS int64 `json:"now_ms"`
	}
	if err := getJSON(ctx, fakeAdmin+"/admin/now", &now); err != nil {
		return 0, err
	}
	after := time.Now()
	mid := before.Add(after.Sub(before) / 2)
	return time.UnixMilli(now.NowMS).Sub(mid), nil
}

func getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func post(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %d", url, resp.StatusCode)
	}
	return nil
}

func download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %d", url, resp.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.ReadFrom(resp.Body)
	return err
}

// applyTenantSettings sets each tenant's inbound limits to the scenario's,
// and clears them on tenants the scenario leaves alone, so one run's
// settings never carry into the next.
func (a *app) applyTenantSettings(ctx context.Context, st *scenario.Setup, sc *scenario.Scenario) error {
	fwd, err := a.k.PortForward(ctx, "kurra", "svc/kurra", "80")
	if err != nil {
		return err
	}
	defer fwd.Stop()
	for _, name := range st.TenantNames() {
		t := st.Tenants[name]
		path := "/api/v1/tenants/" + t.ID + "/settings"
		var cur struct {
			Own map[string]any `json:"own"`
		}
		if err := setup.Do(ctx, fwd.URL(), t.AdminToken, http.MethodGet, path, nil, &cur); err != nil {
			return fmt.Errorf("settings of %s: %w", name, err)
		}
		own := cur.Own
		if own == nil {
			own = map[string]any{}
		}
		for _, k := range []string{"rate_limit_rps", "rate_limit_burst", "rate_limit_concurrency"} {
			delete(own, k)
		}
		if want, ok := sc.Tenants[name]; ok {
			if want.RateLimitRPS != nil {
				own["rate_limit_rps"] = *want.RateLimitRPS
			}
			if want.RateLimitBurst != nil {
				own["rate_limit_burst"] = *want.RateLimitBurst
			}
			if want.RateLimitConcurrency != nil {
				own["rate_limit_concurrency"] = *want.RateLimitConcurrency
			}
		}
		if err := setup.Do(ctx, fwd.URL(), t.AdminToken, http.MethodPut, path, map[string]any{"settings": own}, nil); err != nil {
			return fmt.Errorf("set settings of %s: %w", name, err)
		}
	}
	return nil
}

func (a *app) runJob(ctx context.Context, runID string, sc *scenario.Scenario, pub scenario.Setup, mainURL, regURL, routing, cpu, mem, dir string) error {
	name := "kfq-loadgen"
	scJSON, _ := json.Marshal(sc)
	stJSON, _ := json.Marshal(pub)
	_, _ = a.k.Run(ctx, "-n", "kindfq", "delete", "job", name, "--ignore-not-found", "--wait=true")
	secret := map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata":   map[string]any{"name": name, "namespace": "kindfq"},
		"stringData": map[string]string{"scenario.json": string(scJSON), "setup.json": string(stJSON)},
	}
	deadline := int64(sc.Duration.Seconds()) + 1800
	job := map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": name, "namespace": "kindfq", "labels": map[string]string{"app": "kfq-loadgen"}},
		"spec": map[string]any{
			"backoffLimit": 0, "activeDeadlineSeconds": deadline,
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]string{"app": "kfq-loadgen"}},
				"spec": map[string]any{
					"restartPolicy": "Never",
					"containers": []any{map[string]any{
						"name": "loadgen", "image": a.dep.AgentTag, "imagePullPolicy": "Never",
						"args": []string{"loadgen", "-run", runID, "-main", mainURL, "-registry", regURL, "-routing", routing, "-out", "/out"},
						"resources": map[string]any{
							"requests": map[string]string{"cpu": "500m", "memory": "256Mi"},
							"limits":   map[string]string{"cpu": cpu, "memory": mem},
						},
						"volumeMounts": []any{map[string]any{"name": "in", "mountPath": "/in"}, map[string]any{"name": "out", "mountPath": "/out"}},
					}},
					"volumes": []any{
						map[string]any{"name": "in", "secret": map[string]any{"secretName": name}},
						map[string]any{"name": "out", "emptyDir": map[string]any{}},
					},
				},
			},
		},
	}
	for _, obj := range []any{secret, job} {
		b, _ := json.Marshal(obj)
		if _, err := a.k.RunStdin(ctx, b, "apply", "-f", "-"); err != nil {
			return err
		}
	}
	log.Printf("load generator started (scenario %s, %s load phase)", sc.Name, sc.Duration)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
		var j struct {
			Status struct {
				Succeeded int `json:"succeeded"`
				Failed    int `json:"failed"`
			} `json:"status"`
		}
		if err := a.k.JSON(ctx, &j, "-n", "kindfq", "get", "job", name); err != nil {
			log.Printf("job status: %v", err)
			continue
		}
		if j.Status.Succeeded > 0 || j.Status.Failed > 0 {
			out, _ := a.k.Run(ctx, "-n", "kindfq", "logs", "job/"+name, "--tail=-1")
			_ = os.WriteFile(filepath.Join(dir, "loadgen.log"), out, 0o644)
			if j.Status.Failed > 0 {
				return fmt.Errorf("the load generator failed; see %s", filepath.Join(dir, "loadgen.log"))
			}
			return nil
		}
	}
}

func (a *app) saveLogs(ctx context.Context, dir string, sc *scenario.Scenario) {
	since := fmt.Sprintf("%ds", int(sc.Duration.Seconds())+600)
	out, err := a.k.Run(ctx, "-n", "kurra", "logs", "-l", "app.kubernetes.io/name=kurra", "--since="+since, "--prefix", "--tail=20000", "--max-log-requests=10")
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "kurra.log"), out, 0o644)
	}
}

func (a *app) evaluate(dir, base, ref string) error {
	rep, err := eval.Evaluate(dir, eval.Options{Base: base, Ref: ref})
	if err != nil {
		return err
	}
	txt := rep.Text()
	fmt.Print(txt)
	_ = os.WriteFile(filepath.Join(dir, result.FileEvalText), []byte(txt), 0o644)
	return result.WriteJSON(dir, result.FileEval, rep)
}

func (a *app) eval(args []string) error {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	dir := fs.String("dir", "", "the run's directory")
	base := fs.String("base", "", "a BASE run's directory")
	ref := fs.String("ref", "", "a no-fault reference run's directory")
	_ = fs.Parse(args)
	if *dir == "" {
		return fmt.Errorf("-dir is required")
	}
	return a.evaluate(*dir, *base, *ref)
}

// snapshot scrapes every pod and the node once into a new directory.
func (a *app) snapshot(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("collect", flag.ExitOnError)
	n := fs.Int("count", 1, "scrapes to take")
	interval := fs.Duration("interval", 3*time.Second, "between scrapes")
	_ = fs.Parse(args)
	dir := filepath.Join(a.results, "snapshot-"+time.Now().Format("0102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	proxy, err := a.k.Proxy(ctx)
	if err != nil {
		return err
	}
	defer proxy.Stop()
	scrapes, err := result.CreateJSONL(filepath.Join(dir, result.FileScrapes))
	if err != nil {
		return err
	}
	node, err := result.CreateJSONL(filepath.Join(dir, result.FileNode))
	if err != nil {
		return err
	}
	col := &collect.Collector{K: a.k, ProxyURL: proxy.URL(), Interval: *interval, Scrapes: scrapes, Node: node}
	col.SetPhase("snapshot")
	for i := range *n {
		if i > 0 {
			time.Sleep(*interval)
		}
		col.Once(ctx)
	}
	_ = scrapes.Close()
	_ = node.Close()
	_ = result.WriteJSON(dir, result.FileDeploy, a.dep)
	fmt.Print(eval.NodeSummary(dir))
	log.Printf("snapshot in %s", dir)
	return nil
}

func (a *app) purge(ctx context.Context) error {
	s3, err := a.k.PortForward(ctx, "kurra-deps", "svc/rustfs", "9000")
	if err != nil {
		return err
	}
	defer s3.Stop()
	n, err := setup.Purge(ctx, s3.URL(), a.dep.Edition)
	log.Printf("purge: deleted %d objects from the %s buckets", n, a.dep.Edition)
	return err
}
