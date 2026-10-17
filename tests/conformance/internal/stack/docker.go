package stack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// docker runs the docker CLI and returns trimmed stdout.
func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

var (
	buildMu   sync.Mutex
	buildDone = map[string]bool{}
)

// ensureImage builds image once per process unless it is already current.
// revFn computes a revision string stored as the label "kurra-conformance.rev";
// an image whose label equals it is reused.
func ensureImage(ctx context.Context, image, contextDir, dockerfile string, revFn func(context.Context) (string, error), buildArgs ...string) error {
	buildMu.Lock()
	defer buildMu.Unlock()
	if buildDone[image] {
		return nil
	}
	// Only a success is remembered: a transient failure (a network blip while
	// fetching modules) must not fail every later cell in the run.
	if err := buildImage(ctx, image, contextDir, dockerfile, revFn, buildArgs); err != nil {
		return err
	}
	buildDone[image] = true
	return nil
}

func buildImage(ctx context.Context, image, contextDir, dockerfile string, revFn func(context.Context) (string, error), buildArgs []string) error {
	rev, err := revFn(ctx)
	if err != nil {
		return err
	}
	have, _ := docker(ctx, "image", "inspect", "-f", `{{index .Config.Labels "kurra-conformance.rev"}}`, image)
	if have == rev {
		return nil
	}
	args := []string{"build", "-q", "-f", dockerfile, "-t", image, "--label", "kurra-conformance.rev=" + rev}
	args = append(args, buildArgs...)
	args = append(args, contextDir)
	if _, err := docker(ctx, args...); err != nil {
		return fmt.Errorf("build %s: %w", image, err)
	}
	return nil
}

// repoRev fingerprints the working tree under dir, limited to pathspecs:
// uncommitted changes and untracked files on top of HEAD's content.
func repoRev(ctx context.Context, dir string, pathspecs ...string) (string, error) {
	h := sha256.New()
	for _, spec := range treeSpecs(pathspecs) {
		// A path with no committed version (new, untracked) contributes
		// nothing here; the diff and untracked listing below cover it.
		tree, _ := gitOut(ctx, dir, "rev-parse", spec)
		h.Write([]byte(tree))
	}
	diffArgs := append([]string{"-C", dir, "diff", "HEAD", "--"}, pathspecs...)
	diff, _ := exec.CommandContext(ctx, "git", diffArgs...).Output()
	h.Write(diff)
	lsArgs := append([]string{"-C", dir, "ls-files", "-o", "--exclude-standard", "-z", "--"}, pathspecs...)
	untracked, _ := exec.CommandContext(ctx, "git", lsArgs...).Output()
	for f := range strings.SplitSeq(string(untracked), "\x00") {
		if f == "" {
			continue
		}
		content, _ := exec.CommandContext(ctx, "git", "-C", dir, "hash-object", f).Output()
		h.Write([]byte(f))
		h.Write(content)
	}
	return hex.EncodeToString(h.Sum(nil))[:24], nil
}

// treeSpecs names the committed trees repoRev folds in, so a commit that
// touches only other paths leaves the revision unchanged.
func treeSpecs(pathspecs []string) []string {
	if len(pathspecs) == 0 {
		return []string{"HEAD^{tree}"}
	}
	out := make([]string, 0, len(pathspecs))
	for _, p := range pathspecs {
		if strings.HasPrefix(p, ":") {
			continue // exclusions have no tree of their own
		}
		out = append(out, "HEAD:"+strings.TrimSuffix(p, "/"))
	}
	return out
}

// EnsureClientImage builds image from tests/conformance/images/<dir>, unless
// it is already current. A client image is built when the official one lacks
// something the scenarios run in it, such as curl.
func EnsureClientImage(ctx context.Context, image, dir string) error {
	root, err := repoRoot(ctx)
	if err != nil {
		return err
	}
	confDir := filepath.Join(root, "tests", "conformance")
	imageDir := filepath.Join("images", dir)
	return ensureImage(ctx, image, filepath.Join(confDir, imageDir), filepath.Join(confDir, imageDir, "Dockerfile"),
		func(ctx context.Context) (string, error) { return repoRev(ctx, confDir, imageDir) })
}

// networkDisconnect detaches container from network.
func networkDisconnect(ctx context.Context, network, container string) error {
	_, err := docker(ctx, "network", "disconnect", "-f", network, container)
	return err
}

// networkConnect attaches container to network under aliases.
func networkConnect(ctx context.Context, network, container string, aliases ...string) error {
	args := []string{"network", "connect"}
	for _, a := range aliases {
		args = append(args, "--alias", a)
	}
	_, err := docker(ctx, append(args, network, container)...)
	return err
}
