//go:build !unix

package main

// matchOwner does nothing where files have no Unix owner.
func matchOwner(string, string) error { return nil }
