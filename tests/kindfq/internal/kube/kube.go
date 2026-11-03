// Package kube drives kubectl for the host-side runner: commands, port
// forwards, and the API server proxy used to scrape pods.
package kube

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Kubectl runs kubectl with a fixed kubeconfig.
type Kubectl struct {
	Kubeconfig string
}

func (k Kubectl) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "kubectl", args...)
	c.Env = append(os.Environ(), "KUBECONFIG="+k.Kubeconfig)
	return c
}

// Run runs kubectl and returns its stdout.
func (k Kubectl) Run(ctx context.Context, args ...string) ([]byte, error) {
	return k.RunStdin(ctx, nil, args...)
}

// RunStdin runs kubectl with stdin.
func (k Kubectl) RunStdin(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	c := k.cmd(ctx, args...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	if err := c.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("kubectl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// JSON runs kubectl ... -o json into v.
func (k Kubectl) JSON(ctx context.Context, v any, args ...string) error {
	out, err := k.Run(ctx, append(args, "-o", "json")...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

// Pod is the part of a pod the runner reads.
type Pod struct {
	Name  string
	IP    string
	Ready bool
	Node  string
}

// Pods lists the pods matching selector in ns.
func (k Kubectl) Pods(ctx context.Context, ns, selector string) ([]Pod, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name              string  `json:"name"`
				DeletionTimestamp *string `json:"deletionTimestamp"`
			} `json:"metadata"`
			Spec struct {
				NodeName string `json:"nodeName"`
			} `json:"spec"`
			Status struct {
				PodIP      string `json:"podIP"`
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := k.JSON(ctx, &list, "-n", ns, "get", "pods", "-l", selector); err != nil {
		return nil, err
	}
	var out []Pod
	for _, it := range list.Items {
		if it.Metadata.DeletionTimestamp != nil {
			continue
		}
		p := Pod{Name: it.Metadata.Name, IP: it.Status.PodIP, Node: it.Spec.NodeName}
		for _, c := range it.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				p.Ready = true
			}
		}
		out = append(out, p)
	}
	return out, nil
}

var forwardRe = regexp.MustCompile(`Forwarding from 127\.0\.0\.1:(\d+)`)
var proxyRe = regexp.MustCompile(`Starting to serve on 127\.0\.0\.1:(\d+)`)

// Background is a long-running kubectl (a port forward or the proxy).
type Background struct {
	Port string
	cmd  *exec.Cmd
}

// Stop ends it.
func (b *Background) Stop() {
	if b != nil && b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
	}
}

// URL is http://127.0.0.1:<port>.
func (b *Background) URL() string { return "http://127.0.0.1:" + b.Port }

func (k Kubectl) background(ctx context.Context, re *regexp.Regexp, args ...string) (*Background, error) {
	c := k.cmd(ctx, args...)
	stdout, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errb bytes.Buffer
	c.Stderr = &errb
	if err := c.Start(); err != nil {
		return nil, err
	}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sent := false
		for sc.Scan() {
			if m := re.FindStringSubmatch(sc.Text()); m != nil && !sent {
				found <- m[1]
				sent = true
			}
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	select {
	case port := <-found:
		return &Background{Port: port, cmd: c}, nil
	case <-time.After(30 * time.Second):
		_ = c.Process.Kill()
		_ = c.Wait()
		return nil, fmt.Errorf("kubectl %s did not start: %s", strings.Join(args, " "), errb.String())
	}
}

// PortForward forwards a free local port to target's port in ns.
func (k Kubectl) PortForward(ctx context.Context, ns, target, port string) (*Background, error) {
	return k.background(ctx, forwardRe, "-n", ns, "port-forward", target, ":"+port)
}

// Proxy starts kubectl proxy on a free port.
func (k Kubectl) Proxy(ctx context.Context) (*Background, error) {
	return k.background(ctx, proxyRe, "proxy", "--port=0")
}
