package advisory_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/advisory"
)

func TestVersionFromNPMTarballPath(t *testing.T) {
	tests := []struct {
		name        string
		packageName string
		path        string
		wantVersion string
		wantOK      bool
	}{
		{
			name:        "unscoped package",
			packageName: "left-pad",
			path:        "left-pad-1.3.0.tgz",
			wantVersion: "1.3.0",
			wantOK:      true,
		},
		{
			name:        "scoped package strips the scope segment",
			packageName: "@babel/core",
			path:        "core-1.2.3.tgz",
			wantVersion: "1.2.3",
			wantOK:      true,
		},
		{
			name:        "scoped package with a prerelease version",
			packageName: "@kurra/widget",
			path:        "widget-2.0.0-beta.1.tgz",
			wantVersion: "2.0.0-beta.1",
			wantOK:      true,
		},
		{
			name:        "empty path — the metadata-fetch checkpoint",
			packageName: "left-pad",
			path:        "",
			wantOK:      false,
		},
		{
			name:        "path missing the .tgz suffix",
			packageName: "left-pad",
			path:        "left-pad-1.3.0.tar.gz",
			wantOK:      false,
		},
		{
			name:        "path with no version segment at all",
			packageName: "left-pad",
			path:        "left-pad.tgz",
			wantOK:      false,
		},
		{
			name:        "path for a different package name entirely",
			packageName: "left-pad",
			path:        "right-pad-1.3.0.tgz",
			wantOK:      false,
		},
		{
			name:        "scoped package but path still carries the scope prefix (malformed)",
			packageName: "@babel/core",
			path:        "@babel/core-1.2.3.tgz",
			wantOK:      false,
		},
		{
			name:        "path is exactly the name-dash prefix with nothing after it",
			packageName: "left-pad",
			path:        "left-pad-.tgz",
			wantOK:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, ok := advisory.VersionFromNPMTarballPath(tt.packageName, tt.path)
			if ok != tt.wantOK {
				t.Fatalf("VersionFromNPMTarballPath(%q, %q) ok = %v, want %v", tt.packageName, tt.path, ok, tt.wantOK)
			}
			if ok && version != tt.wantVersion {
				t.Fatalf("VersionFromNPMTarballPath(%q, %q) version = %q, want %q", tt.packageName, tt.path, version, tt.wantVersion)
			}
		})
	}
}
