package apkfile

import (
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kurra-dev/kurra/internal/apkversion"
)

var archRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ValidName reports whether s is an acceptable package name.
func ValidName(s string) bool { return apkversion.ValidName(s) }

// ValidArch reports whether s is an acceptable architecture name.
func ValidArch(s string) bool { return archRe.MatchString(s) }

// PkgInfo is the content of a package's .PKGINFO.
type PkgInfo struct {
	Name        string
	Version     string // pkgver, revision included
	Description string
	URL         string
	Arch        string
	Origin      string
	Maintainer  string
	Packager    string
	Commit      string
	License     string
	// DataHash is the hex SHA-256 of the data segment, "" if absent.
	DataHash         string
	BuildDate        int64
	Size             int64 // installed size
	ProviderPriority int
	Depends          []string
	Provides         []string
	// InstallIf holds each install_if line as written.
	InstallIf []string
	Replaces  []string
	Triggers  []string
}

// ParsePkgInfo parses and validates the text of a .PKGINFO.
func ParsePkgInfo(b []byte) (*PkgInfo, error) {
	if len(b) > MaxPkgInfoBytes {
		return nil, invalid(".PKGINFO is too large")
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return nil, invalid(".PKGINFO is not text")
	}
	var p PkgInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, invalid("malformed .PKGINFO line %q", line)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "depend":
			p.Depends = append(p.Depends, v)
			continue
		case "provides":
			p.Provides = append(p.Provides, v)
			continue
		case "install_if":
			p.InstallIf = append(p.InstallIf, v)
			continue
		case "replaces":
			p.Replaces = append(p.Replaces, v)
			continue
		case "triggers":
			p.Triggers = append(p.Triggers, v)
			continue
		}
		if seen[k] {
			return nil, invalid("duplicate .PKGINFO field %q", k)
		}
		seen[k] = true
		var err error
		switch k {
		case "pkgname":
			p.Name = v
		case "pkgver":
			p.Version = v
		case "pkgdesc":
			p.Description = v
		case "url":
			p.URL = v
		case "arch":
			p.Arch = v
		case "origin":
			p.Origin = v
		case "maintainer":
			p.Maintainer = v
		case "packager":
			p.Packager = v
		case "commit":
			p.Commit = v
		case "license":
			p.License = v
		case "datahash":
			p.DataHash = strings.ToLower(v)
		case "builddate":
			p.BuildDate, err = strconv.ParseInt(v, 10, 64)
		case "size":
			p.Size, err = strconv.ParseInt(v, 10, 64)
		case "provider_priority":
			var n int64
			n, err = strconv.ParseInt(v, 10, 32)
			p.ProviderPriority = int(n)
		}
		if err != nil || (k == "size" && p.Size < 0) || (k == "builddate" && p.BuildDate < 0) {
			return nil, invalid("bad .PKGINFO %s %q", k, v)
		}
	}
	if !ValidName(p.Name) {
		return nil, invalid("bad pkgname %q", p.Name)
	}
	if !apkversion.Valid(p.Version) {
		return nil, invalid("bad pkgver %q", p.Version)
	}
	if !ValidArch(p.Arch) {
		return nil, invalid("bad arch %q", p.Arch)
	}
	if p.DataHash != "" {
		if d, err := hex.DecodeString(p.DataHash); err != nil || len(d) != 32 {
			return nil, invalid("bad datahash %q", p.DataHash)
		}
	}
	if p.Origin != "" && !ValidName(p.Origin) {
		return nil, invalid("bad origin %q", p.Origin)
	}
	probe := IndexEntry{
		Name: p.Name, Version: p.Version, Description: p.Description, URL: p.URL, License: p.License,
		Origin: p.Origin, Maintainer: p.Maintainer, Commit: p.Commit, Depends: p.Depends, Provides: p.Provides,
	}
	for _, l := range p.InstallIf {
		probe.InstallIf = append(probe.InstallIf, strings.Fields(l)...)
	}
	if err := probe.validateFields(); err != nil {
		return nil, err
	}
	return &p, nil
}
