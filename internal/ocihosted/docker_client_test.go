package ocihosted_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const dindImage = "docker:dind"

// dockerDaemon is a Docker daemon in a container that trusts the registry
// host over plain HTTP and reaches the test's listener through the host
// gateway. It is the real docker client and daemon, not a stand-in.
type dockerDaemon struct {
	t    *testing.T
	name string
}

func startDockerDaemon(t *testing.T, host, hostport string) *dockerDaemon {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}
	if err := exec.Command("docker", "image", "inspect", dindImage).Run(); err != nil {
		t.Skipf("image %s is not available locally (docker pull %s)", dindImage, dindImage)
	}
	d := &dockerDaemon{t: t, name: fmt.Sprintf("kurra-test-dind-%d", time.Now().UnixNano())}
	out, err := exec.Command("docker", "run", "-d", "--privileged", "--name", d.name,
		"--add-host", host+":host-gateway", "-e", "DOCKER_TLS_CERTDIR=",
		dindImage, "--insecure-registry="+hostport).CombinedOutput()
	if err != nil {
		t.Skipf("cannot start a privileged %s container: %v\n%s", dindImage, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", d.name).Run() })
	deadline := time.Now().Add(90 * time.Second)
	for {
		if _, err := d.run("docker", "info"); err == nil {
			return d
		}
		if time.Now().After(deadline) {
			t.Skip("the docker daemon in the container did not start")
		}
		time.Sleep(time.Second)
	}
}

// run executes a command in the daemon's container and returns its output.
func (d *dockerDaemon) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", append([]string{"exec", d.name}, args...)...).CombinedOutput()
	return string(out), err
}

// listenRegistry serves the stack's registry hostnames on a free port of all
// interfaces and returns the port.
func (s *stack) listenRegistry() string {
	s.t.Helper()
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		s.t.Fatal(err)
	}
	srv := &http.Server{Handler: s.handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	s.t.Cleanup(func() { _ = srv.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// docker push to a strict registry prints the registry's refusal, and the
// push goes through once a reservation covers the repository.
func TestDockerClientPushHonoursReservations(t *testing.T) {
	s := newStack(t)
	s.setStrict(&s.regA, true)
	port := s.listenRegistry()
	hostport := s.hostA + ":" + port
	d := startDockerDaemon(t, s.hostA, hostport)

	if out, err := d.run("sh", "-c", "echo hello > /f && tar cf /f.tar f && docker import /f.tar kurra-test/img:v1"); err != nil {
		t.Fatalf("build the test image: %v\n%s", err, out)
	}
	for _, repo := range []string{"team/app", "team-two/app", "other"} {
		if out, err := d.run("docker", "tag", "kurra-test/img:v1", hostport+"/"+repo+":v1"); err != nil {
			t.Fatalf("tag %s: %v\n%s", repo, err, out)
		}
	}
	if out, err := d.run("docker", "login", hostport, "-u", "kurra", "-p", "member"); err != nil {
		t.Fatalf("docker login: %v\n%s", err, out)
	}

	// Nothing is reserved yet.
	out, err := d.run("docker", "push", hostport+"/team/app:v1")
	t.Logf("docker push with no reservation:\n%s", out)
	if err == nil {
		t.Fatal("docker push to a strict registry with no reservation succeeded")
	}
	for _, want := range []string{"error from registry:", `no reservation of this registry covers the repository "team/app"`, "strict mode"} {
		if !strings.Contains(out, want) {
			t.Fatalf("docker push output lacks %q:\n%s", want, out)
		}
	}

	s.mustReserve(s.regA.ID, "team")
	out, err = d.run("docker", "push", hostport+"/team/app:v1")
	t.Logf("docker push inside the reservation:\n%s", out)
	if err != nil || !strings.Contains(out, "digest: sha256:") {
		t.Fatalf("docker push inside the reservation: %v\n%s", err, out)
	}
	if !s.everHostedHas("team/app") {
		t.Error("the pushed repository is not in the ever-hosted record")
	}

	// The reservation is a path prefix: "team" does not cover "team-two".
	for _, repo := range []string{"team-two/app", "other"} {
		out, err = d.run("docker", "push", hostport+"/"+repo+":v1")
		t.Logf("docker push of %s outside the reservation:\n%s", repo, out)
		if err == nil || !strings.Contains(out, "error from registry:") {
			t.Fatalf("docker push of %s: err = %v\n%s", repo, err, out)
		}
	}

	// What was pushed pulls back.
	if out, err := d.run("sh", "-c", "docker rmi "+hostport+"/team/app:v1 && docker pull "+hostport+"/team/app:v1"); err != nil {
		t.Fatalf("docker pull: %v\n%s", err, out)
	}
}
