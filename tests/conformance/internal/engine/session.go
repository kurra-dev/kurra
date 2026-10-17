package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/redact"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// ExecResult is the outcome of one command in a client container. Output is
// redacted.
type ExecResult struct {
	Argv     []string
	ExitCode int
	Stdout   string
	Stderr   string
	Duration time.Duration
	TimedOut bool
}

// Output is stdout and stderr joined, for diagnostics.
func (r ExecResult) Output() string {
	return strings.TrimSpace(r.Stdout + "\n" + r.Stderr)
}

// Session is one ephemeral client container.
type Session struct {
	id      string
	workdir string
	closeFn func(context.Context)
}

// newSession starts a client container for spec configured by setup.
func newSession(ctx context.Context, st *stack.Stack, spec ClientSpec, setup ClientSetup, hosts []string) (*Session, error) {
	files := make([]stack.ClientFile, len(setup.Files))
	for i, f := range setup.Files {
		files[i] = stack.ClientFile{Path: f.Path, Content: f.Content, Mode: f.Mode}
	}
	if spec.Build != "" {
		if err := stack.EnsureClientImage(ctx, spec.Image, spec.Build); err != nil {
			return nil, err
		}
	}
	id, closeFn, err := st.NewClient(ctx, spec.Image, setup.Env, files, hosts)
	if err != nil {
		return nil, err
	}
	return &Session{id: id, workdir: setup.Workdir, closeFn: closeFn}, nil
}

// Exec runs cmd in the container.
func (s *Session) Exec(ctx context.Context, cmd Command) ExecResult {
	timeout := cmd.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{"exec"}
	if s.workdir != "" {
		args = append(args, "-w", s.workdir)
	}
	keys := make([]string, 0, len(cmd.Env))
	for k := range cmd.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+cmd.Env[k])
	}
	args = append(args, s.id)
	args = append(args, cmd.Argv...)

	var stdout, stderr bytes.Buffer
	c := exec.CommandContext(ctx, "docker", args...)
	c.Stdout, c.Stderr = &stdout, &stderr
	start := time.Now()
	err := c.Run()
	res := ExecResult{
		Argv:     cmd.Argv,
		Stdout:   redact.String(stdout.String()),
		Stderr:   redact.String(stderr.String()),
		Duration: time.Since(start),
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.ExitCode = ee.ExitCode()
	default:
		res.ExitCode = -1
		res.Stderr += fmt.Sprintf("\n[harness] %v", err)
	}
	if ctx.Err() != nil {
		res.TimedOut = true
		res.ExitCode = -1
	}
	return res
}

// ReadFile returns the contents of a file in the container.
func (s *Session) ReadFile(ctx context.Context, path string) ([]byte, error) {
	// Not through Exec, which redacts its output: a file's real bytes are
	// wanted here.
	var stdout, stderr bytes.Buffer
	c := exec.CommandContext(ctx, "docker", "exec", s.id, "cat", path)
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("read %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// WriteFile creates or replaces a file in the container.
func (s *Session) WriteFile(ctx context.Context, path string, content []byte) error {
	c := exec.CommandContext(ctx, "docker", "exec", "-i", s.id, "sh", "-c", `mkdir -p "$(dirname "$1")" && cat > "$1"`, "sh", path)
	c.Stdin = bytes.NewReader(content)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("write %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Close removes the container.
func (s *Session) Close(ctx context.Context) {
	if s.closeFn != nil {
		s.closeFn(ctx)
	}
}
