// Command kfq-agent is the in-cluster half of the kind fair-queuing
// validation: `kfq-agent fakeup` serves the fake upstream hosts and their
// admin API, and `kfq-agent loadgen` runs one scenario against kurra and
// stores its results on the fake upstream for the host-side runner to fetch.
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
	"syscall"
	"time"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/loadgen"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: kfq-agent fakeup|loadgen [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "fakeup":
		err = runFakeup(ctx, os.Args[2:])
	case "loadgen":
		err = runLoadgen(ctx, os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Fatal(err)
	}
}

func runFakeup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("fakeup", flag.ExitOnError)
	listen := fs.String("listen", ":5000", "upstream hosts' address")
	admin := fs.String("admin", ":9000", "admin API address")
	results := fs.String("results", "/data/results", "where load generator results are kept")
	_ = fs.Parse(args)
	s := fakeup.New(fakeup.DefaultHosts(), *results)
	up := &http.Server{Addr: *listen, Handler: s, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	s.CloseIdle = func() {
		up.SetKeepAlivesEnabled(false)
		up.SetKeepAlivesEnabled(true)
	}
	ad := &http.Server{Addr: *admin, Handler: s.Admin(), ReadHeaderTimeout: 30 * time.Second}
	errc := make(chan error, 2)
	go func() { errc <- up.ListenAndServe() }()
	go func() { errc <- ad.ListenAndServe() }()
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.Rec.Sample()
			}
		}
	}()
	log.Printf("fakeup: hosts on %s, admin on %s", *listen, *admin)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = up.Shutdown(sctx)
		_ = ad.Shutdown(sctx)
		return nil
	}
}

func runLoadgen(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("loadgen", flag.ExitOnError)
	scPath := fs.String("scenario", "/in/scenario.json", "scenario file")
	setupPath := fs.String("setup", "/in/setup.json", "setup file")
	run := fs.String("run", "", "run id")
	mainURL := fs.String("main", "", "kurra main listener URL, through the routing under test")
	regURL := fs.String("registry", "", "kurra registry listener URL, through the routing under test")
	fake := fs.String("fake", "http://fakeup-admin.kindfq.svc.cluster.local:9000", "fake upstream admin URL")
	routing := fs.String("routing", "", "routing name, recorded")
	out := fs.String("out", "/tmp/kfq-out", "local output directory")
	_ = fs.Parse(args)
	if *run == "" || *mainURL == "" || *regURL == "" {
		return fmt.Errorf("-run, -main and -registry are required")
	}
	sc, err := scenario.Load(*scPath)
	if err != nil {
		return err
	}
	var setup scenario.Setup
	b, err := os.ReadFile(*setupPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &setup); err != nil {
		return err
	}
	lg, err := loadgen.Run(ctx, &loadgen.Config{Run: *run, Scenario: sc, Setup: setup, MainURL: *mainURL, RegistryURL: *regURL, FakeAdmin: *fake, Routing: *routing, OutDir: *out})
	if err != nil {
		return err
	}
	for _, name := range []string{result.FileLoadgen, result.FileRecords} {
		if err := upload(ctx, *fake, *run, filepath.Join(*out, name), name); err != nil {
			return err
		}
	}
	log.Printf("loadgen: %d records, results stored as %s", lg.Records, *run)
	return nil
}

func upload(ctx context.Context, fake, run, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, fake+"/admin/results/"+run+"/"+name, f)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("upload %s: status %d", name, resp.StatusCode)
	}
	return nil
}
