package advisory

import "testing"

func TestVersionFromPyPIFilename(t *testing.T) {
	tests := []struct {
		name        string
		pkgName     string
		path        string
		wantVersion string
		wantOK      bool
	}{
		{
			name:        "normal wheel",
			pkgName:     "Django",
			path:        "Django-4.2.1-py3-none-any.whl",
			wantVersion: "4.2.1",
			wantOK:      true,
		},
		{
			name:        "wheel with a build tag",
			pkgName:     "name",
			path:        "name-1.0-1-py3-none-any.whl",
			wantVersion: "1.0",
			wantOK:      true,
		},
		{
			name:        "sdist tar.gz",
			pkgName:     "requests",
			path:        "requests-2.31.0.tar.gz",
			wantVersion: "2.31.0",
			wantOK:      true,
		},
		{
			name:        "legacy tar.bz2 sdist",
			pkgName:     "somepkg",
			path:        "somepkg-1.0.tar.bz2",
			wantVersion: "1.0",
			wantOK:      true,
		},
		{
			name:        "zip sdist",
			pkgName:     "somepkg",
			path:        "somepkg-1.0.zip",
			wantVersion: "1.0",
			wantOK:      true,
		},
		{
			name:        "name containing a hyphen",
			pkgName:     "scikit-learn",
			path:        "scikit-learn-1.3.0-cp311-cp311-manylinux.whl",
			wantVersion: "1.3.0",
			wantOK:      true,
		},
		{
			name:        "case and separator mismatch between requested name and filename",
			pkgName:     "My.Package",
			path:        "my_package-1.0.0.tar.gz",
			wantVersion: "1.0.0",
			wantOK:      true,
		},
		{
			name:    "unrecognized extension",
			pkgName: "somepkg",
			path:    "somepkg-1.0.0.exe",
			wantOK:  false,
		},
		{
			name:    "filename doesn't start with the name at all",
			pkgName: "somepkg",
			path:    "other-1.0.0.tar.gz",
			wantOK:  false,
		},
		{
			name:    "empty path — the metadata-fetch checkpoint",
			pkgName: "somepkg",
			path:    "",
			wantOK:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, ok := VersionFromPyPIFilename(tt.pkgName, tt.path)
			if ok != tt.wantOK {
				t.Fatalf("VersionFromPyPIFilename(%q, %q) ok = %v, want %v", tt.pkgName, tt.path, ok, tt.wantOK)
			}
			if ok && version != tt.wantVersion {
				t.Fatalf("VersionFromPyPIFilename(%q, %q) version = %q, want %q", tt.pkgName, tt.path, version, tt.wantVersion)
			}
		})
	}
}
