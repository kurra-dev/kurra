// Command conformance runs real package-manager clients against kurra.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/ecosystems"
	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/reporting"
	"github.com/kurra-dev/kurra/tests/conformance/scenarios"
)

const usage = `usage:
  conformance list ecosystems|clients|scenarios
  conformance test [flags]        (run with -h for flags)

Select cells with --ecosystem, --client, --version, --scenario, --category
(each takes a comma-separated list), or run everything with --all.`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, errTestsFailed) {
			fmt.Fprintln(os.Stderr, "conformance:", err)
		}
		os.Exit(1)
	}
}

var errTestsFailed = errors.New("tests failed")

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "list":
		return list(args[1:], stdout)
	case "test":
		return test(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], usage)
}

func list(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: conformance list ecosystems|clients|scenarios")
	}
	switch args[0] {
	case "ecosystems":
		for _, a := range ecosystems.All() {
			fmt.Fprintln(out, a.Name())
		}
	case "clients":
		for _, a := range ecosystems.All() {
			for _, c := range a.Clients() {
				fmt.Fprintf(out, "%s\t%s %s\t%s\n", c.Ecosystem, c.Client, c.Version, c.Image)
			}
		}
	case "scenarios":
		for _, s := range scenarios.All() {
			fmt.Fprintf(out, "%s\t%s\t%s\n", s.Category, s.Name, s.Description)
		}
	default:
		return fmt.Errorf("unknown list %q", args[0])
	}
	return nil
}

func csv(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func test(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		eco      = fs.String("ecosystem", "", "ecosystems to run (comma-separated)")
		client   = fs.String("client", "", "clients to run, e.g. npm,pnpm")
		version  = fs.String("version", "", "client versions to run, e.g. 10,11")
		versions = fs.String("versions", "", "alias for --version")
		scenario = fs.String("scenario", "", "scenarios to run")
		category = fs.String("category", "", "scenario categories: install, cache, failures, auth, security")
		all      = fs.Bool("all", false, "run every cell")
		keep     = fs.Bool("keep-containers", false, "leave containers and networks running for debugging")
		verbose  = fs.Bool("verbose", false, "stream scenario logs while running")
		format   = fs.String("format", "terminal", "terminal | json | junit")
		output   = fs.String("output", "", "write the json/junit report here (default stdout)")
		parallel = fs.Int("parallel", 4, "cells to run at once")
		outDir   = fs.String("artifacts", "conformance-artifacts", "directory for failure artifacts")
		image    = fs.String("kurra-image", os.Getenv("CONFORMANCE_KURRA_IMAGE"), "use this kurra image instead of building from the working tree")
		matrix   = fs.Bool("matrix", false, "print the compatibility matrix after the summary")
		markdown = fs.Bool("markdown", false, "render the matrix as markdown")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" {
		*version = *versions
	}
	f := engine.Filter{
		Ecosystems: csv(*eco),
		Clients:    csv(*client),
		Versions:   csv(*version),
		Scenarios:  csv(*scenario),
		Categories: csv(*category),
	}
	filtered := len(f.Ecosystems)+len(f.Clients)+len(f.Versions)+len(f.Scenarios)+len(f.Categories) > 0
	if !filtered && !*all {
		return errors.New("select what to run with --ecosystem/--client/--version/--scenario/--category, or pass --all")
	}
	switch *format {
	case "terminal", "json", "junit":
	default:
		return fmt.Errorf("unknown --format %q", *format)
	}

	cells := engine.Matrix(ecosystems.All(), scenarios.All(), f)
	if len(cells) == 0 {
		return errors.New("no cells match the selection (see: conformance list clients|scenarios)")
	}
	if *keep {
		// The reaper would remove what --keep-containers is meant to keep.
		_ = os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := engine.RunOptions{
		OutDir:     *outDir,
		Keep:       *keep,
		KurraImage: *image,
		Parallel:   *parallel,
		OnResult: func(r engine.Result) {
			fmt.Fprintf(stderr, "%-5s %s (%s)\n", strings.ToUpper(string(r.Status)), r.ID(), r.Duration.Round(100*time.Millisecond))
		},
	}
	if *verbose {
		opts.Logf = func(format string, a ...any) { fmt.Fprintf(stderr, format+"\n", a...) }
	}
	fmt.Fprintf(stderr, "running %d cell(s)\n", len(cells))
	runner := engine.NewRunner(opts)
	results := runner.RunCells(ctx, cells)
	runner.Close(context.WithoutCancel(ctx))

	if err := report(*format, *output, results, stdout, stderr); err != nil {
		return err
	}
	fmt.Fprint(stderr, "\n", reporting.Summary(results))
	if *matrix {
		fmt.Fprint(stderr, "\n", reporting.Matrix(results, *markdown), "\n", reporting.Certification(results))
	}
	if reporting.Count(results).Failed > 0 {
		return errTestsFailed
	}
	return nil
}

func report(format, output string, results []engine.Result, stdout, stderr io.Writer) error {
	if format == "terminal" {
		return nil
	}
	w := stdout
	if output != "" {
		fh, err := os.Create(output)
		if err != nil {
			return err
		}
		defer func() { _ = fh.Close() }()
		w = fh
	}
	if format == "json" {
		return reporting.WriteJSON(w, results)
	}
	return reporting.WriteJUnit(w, results)
}
