package main

import (
	"log/slog"
	"net"
	"strings"
)

// warnIfExposed logs a warning when addr, the address of a listener that has
// no authentication of its own (the River UI, the metrics and pprof mux), is
// reachable from beyond this machine: a host that is not a loopback address,
// or none, which binds every interface. A container has to bind every
// interface for its published ports to work, so this warns rather than
// refuses; what keeps it private there is how the port is published.
func warnIfExposed(name, addr string) {
	if exposedBeyondLoopback(addr) {
		slog.Warn("listener has no authentication and is not bound to a loopback address: anything that can reach it can use it; publish it on a private interface only",
			"listener", name, "addr", addr)
	}
}

func exposedBeyondLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return true
	}
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
