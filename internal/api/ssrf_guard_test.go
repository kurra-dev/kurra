package api

import (
	"context"
	"testing"
)

func TestIsSafeUpstreamHost(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		host string
		want bool
	}{
		{"registry-1.docker.io", true},
		{"deb.debian.org", true},
		{"127.0.0.1", false},
		{"127.0.0.53", false},
		{"::1", false},
		{"169.254.169.254", false}, // cloud metadata endpoint
		{"168.63.129.16", false},   // Azure WireServer
		{"fd00:ec2::254", false},   // AWS IMDS over IPv6
		{"[fd00:ec2::254]", false},
		{"metadata.google.internal", false},
		{"2130706433", false}, // 127.0.0.1 as one number
		{"10.0.0.5", false},
		{"172.16.0.5", false},
		{"192.168.1.1", false},
		{"0.0.0.0", false},
		{"localhost", false},
		{"host.docker.internal", false},
		{"LOCALHOST", false}, // case-insensitive
		{"a-hostname-that-almost-certainly-does-not-resolve.invalid", true}, // fail-open on lookup failure
	}
	for _, c := range cases {
		if got := IsSafeUpstreamHost(ctx, "", c.host); got != c.want {
			t.Errorf("IsSafeUpstreamHost(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}

func TestIsSafeUpstreamHostPort(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		hostport string
		want     bool
	}{
		{"registry-1.docker.io", true},
		{"registry-1.docker.io:443", true},
		{"127.0.0.1:8899", false},
		{"host.docker.internal:5001", false},
		{"169.254.169.254:80", false},
		{"[fd00:ec2::254]:80", false},
		{"[::1]", false},
	}
	for _, c := range cases {
		if got := IsSafeUpstreamHostPort(ctx, "", c.hostport); got != c.want {
			t.Errorf("IsSafeUpstreamHostPort(%q) = %v, want %v", c.hostport, got, c.want)
		}
	}
}

func TestIsSafeUpstreamURL(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		url  string
		want bool
	}{
		{"https://deb.debian.org/debian", true},
		{"http://127.0.0.1:8899", false},
		{"http://169.254.169.254/latest/meta-data/", false},
		{"http://168.63.129.16/metadata/", false},
		{"http://10.0.0.5/", false},
		{"not-a-url-at-all-%zz", false},
	}
	for _, c := range cases {
		if got := IsSafeUpstreamURL(ctx, "", c.url); got != c.want {
			t.Errorf("IsSafeUpstreamURL(%q) = %v, want %v", c.url, got, c.want)
		}
	}
}

func TestIsSafeUpstreamHost_AllowPrivateUpstreamsOverride(t *testing.T) {
	SetAllowPrivateUpstreams(true)
	defer SetAllowPrivateUpstreams(false)

	if !IsSafeUpstreamHost(context.Background(), "", "127.0.0.1") {
		t.Error("expected 127.0.0.1 to be allowed once SetAllowPrivateUpstreams(true) is set")
	}
}
