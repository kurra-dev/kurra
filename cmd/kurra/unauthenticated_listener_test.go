package main

import "testing"

func TestExposedBeyondLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		":8082":          true, // every interface
		"0.0.0.0:8082":   true,
		"[::]:8082":      true,
		"10.1.2.3:8082":  true,
		"example.com:80": true,
		"8082":           true, // not host:port: no host to trust
		"127.0.0.1:8082": false,
		"127.9.9.9:8082": false,
		"[::1]:8082":     false,
		"localhost:8082": false,
	} {
		if got := exposedBeyondLoopback(addr); got != want {
			t.Errorf("exposedBeyondLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}
