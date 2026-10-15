// Package perm holds the RBAC permission keys the conformance suite names.
// This module cannot import internal/rbac, so they are spelled here;
// internal/rbac's TestConformancePermKeysAreInCatalog fails if one drifts
// from the catalog.
package perm

const (
	NPMPull  = "npm:pull"
	PyPIPull = "pypi:pull"
)
