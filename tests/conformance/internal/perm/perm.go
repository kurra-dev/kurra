// Package perm holds the RBAC permission keys the conformance suite names.
// This module cannot import internal/rbac, so they are spelled here;
// internal/rbac's TestConformancePermKeysAreInCatalog fails if one drifts
// from the catalog.
package perm

const (
	NPMPull   = "npm:pull"
	PyPIPull  = "pypi:pull"
	CargoPull = "cargo:pull"
	NuGetPull = "nuget:pull"
	// RubyGemsPull is the pull permission of RubyGems registries.
	RubyGemsPull = "rubygems:pull"
	// ComposerPull is the pull permission of Composer registries.
	ComposerPull = "composer:pull"
	// GoPull is the pull permission of Go registries.
	GoPull = "go:pull"
	// MavenPull is the pull permission of Maven registries.
	MavenPull = "maven:pull"
	// TerraformPull is the pull permission of Terraform registries.
	TerraformPull = "terraform:pull"
	// HelmPull is the pull permission of Helm registries.
	HelmPull = "helm:pull"
	// DockerPull is the pull permission of Docker registries.
	DockerPull = "oci:pull"
	// AptPull is the pull permission of apt repositories.
	AptPull = "apt:pull"
	// ApkPull is the pull permission of apk repositories.
	ApkPull = "apk:pull"
	// RPMPull is the pull permission of rpm repositories.
	RPMPull = "rpm:pull"
)
