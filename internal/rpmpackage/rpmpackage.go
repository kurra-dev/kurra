// Package rpmpackage is a tenant's own published RPM packages, scoped
// to one specific internal/rpmupstream.Upstream row (the one with
// Kind=="published" — see that field's doc). Same posture as
// internal/composerpackage: yum/dnf has no fixed mirror to shadow at
// all, so kurra is unconditionally the origin for a "published" row.
//
// Unlike internal/composerpackage/internal/gomodpackage (grouped by
// package name, with a child table for versions — Composer's p2
// protocol and GOPROXY both group that way), this is a flat table of
// NEVRA (name-epoch-version-release-arch) entries: RPM's own
// primary.xml lists every NEVRA combination as its own <package>
// element, not a member of a "versions" array under one parent name —
// see the rpm_packages migration's comment. So there's no separate
// "Package" vs. "Version" type here, just Package.
package rpmpackage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by a Store lookup when the requested package
// doesn't exist.
var ErrNotFound = errors.New("rpmpackage: not found")

// ErrPackageExists is returned by PutPackage when this exact NEVRA is
// already uploaded — immutable once published, same posture as
// internal/gomodpackage/internal/composerpackage.
var ErrPackageExists = errors.New("rpmpackage: package already published")

// DependencyFlag is rpm's comparator for a Provides/Requires entry, as
// a short label rather than rpm's own bitmask — kept independent of the
// parsing library's own types so a Dependency value can round-trip
// through jsonb without pulling that package into every reader of this
// one.
type DependencyFlag string

const (
	FlagNone           DependencyFlag = ""
	FlagEqual          DependencyFlag = "EQ"
	FlagLesser         DependencyFlag = "LT"
	FlagGreater        DependencyFlag = "GT"
	FlagLesserOrEqual  DependencyFlag = "LE"
	FlagGreaterOrEqual DependencyFlag = "GE"
)

// Dependency is one Provides or Requires entry, extracted from an
// uploaded .rpm's own header at upload time — see the rpm_packages
// migration's comment on provides/requires.
type Dependency struct {
	Name    string         `json:"name"`
	Flags   DependencyFlag `json:"flags,omitempty"`
	Epoch   int            `json:"epoch,omitempty"`
	Version string         `json:"version,omitempty"`
	Release string         `json:"release,omitempty"`
}

// Package is one tenant's published RPM package: one NEVRA, scoped to
// one upstream row.
type Package struct {
	ID          string
	TenantID    string
	UpstreamID  string
	Name        string
	Epoch       int
	Version     string
	Release     string
	Arch        string
	Summary     string
	Description string
	License     string
	BuildTime   time.Time
	// SizeInstalled is the package's installed (uncompressed) size in
	// bytes — primary.xml's <size installed="...">, distinct from
	// SizeBytes (the .rpm file's own size on disk/in storage).
	SizeInstalled int64
	Provides      []Dependency
	Requires      []Dependency
	ContentDigest string // sha256 of the .rpm; also its blob storage key
	SizeBytes     int64
	CreatedAt     time.Time
}

// Store persists a tenant's published RPM packages.
type Store interface {
	// ListPackages returns every package uploaded for this upstream —
	// internal/rpmhosted uses this to build a fresh primary.xml on
	// every read (server-built, never a durably-cached blob, same
	// posture as npm's packument).
	ListPackages(ctx context.Context, tenantID, upstreamID string) ([]Package, error)

	// GetPackage returns ErrNotFound if no package by this
	// name+version+release+arch has been uploaded for this upstream.
	// Deliberately ignores Epoch: a package file's own path (unlike
	// primary.xml's separate <version epoch="..."> attribute) never
	// encodes epoch either in a real RPM repo — dnf/createrepo don't
	// need it to be path-unique — so this matches real-world practice
	// rather than inventing a kurra-specific epoch-in-path convention.
	// Two uploads sharing name+version+release+arch but differing only
	// in epoch would collide here, so PutPackage rejects the second one.
	GetPackage(ctx context.Context, tenantID, upstreamID, name, version, release, arch string) (Package, error)

	// PutPackage inserts p. Returns ErrPackageExists, without calling
	// store, if this name+version+release+arch is already uploaded for
	// this upstream under any epoch: they share one .rpm path and one
	// blob key (see GetPackage).
	//
	// The inserted row is the upload's claim:
	// store writes the .rpm after the insert
	// and before commit, so a concurrent upload of the same package waits
	// on the claim and then gets ErrPackageExists. If store fails, nothing
	// is committed; store must clean up its own partial write before
	// returning, while the claim is still held.
	PutPackage(ctx context.Context, tenantID, upstreamID string, p Package, store func(ctx context.Context) error) (Package, error)
}
