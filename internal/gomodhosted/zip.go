package gomodhosted

import (
	"archive/zip"
	"fmt"
	"io"
	"strings"

	"golang.org/x/mod/modfile"
	modzip "golang.org/x/mod/zip"
)

// readGoModFromZip opens zipPath (already validated by
// golang.org/x/mod/zip.CheckZip) and returns the content of
// "<module>@<version>/go.mod", and whether the zip has one. The module zip
// layout allows go.mod only there (see the golang.org/x/mod/zip package doc).
func readGoModFromZip(zipPath, modulePath, version string) (content string, found bool, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", false, fmt.Errorf("open validated zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	want := modulePath + "@" + version + "/go.mod"
	for _, f := range zr.File {
		if f.Name != want {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", false, fmt.Errorf("open go.mod: %w", err)
		}
		defer func() { _ = rc.Close() }()

		// CheckZip bounds the declared size and archive/zip the inflated
		// bytes to it; the limit keeps the bound local.
		data, err := io.ReadAll(io.LimitReader(rc, modzip.MaxGoMod+1))
		if err != nil {
			return "", false, fmt.Errorf("read go.mod: %w", err)
		}
		if len(data) > modzip.MaxGoMod {
			return "", false, fmt.Errorf("go.mod too large (max size is %d bytes)", modzip.MaxGoMod)
		}
		return string(data), true, nil
	}
	return "", false, nil
}

// goModFor validates the go.mod of an uploaded zip and returns the text the
// version's .mod is served with. A go.mod must parse and declare exactly the
// module path the zip is uploaded under, as the go command checks when it
// downloads the module. A version marked +incompatible predates modules, so a
// zip without go.mod is allowed there and is served the go.mod the go command
// would synthesize; any other version needs its go.mod.
func goModFor(zipPath, modulePath, version string) (string, error) {
	content, found, err := readGoModFromZip(zipPath, modulePath, version)
	if err != nil {
		return "", err
	}
	if !found {
		if strings.HasSuffix(version, "+incompatible") {
			return "module " + modulePath + "\n", nil
		}
		return "", fmt.Errorf("no go.mod found at %s@%s/go.mod", modulePath, version)
	}
	f, err := modfile.ParseLax("go.mod", []byte(content), nil)
	if err != nil {
		return "", fmt.Errorf("go.mod does not parse: %w", err)
	}
	if f.Module == nil {
		return "", fmt.Errorf("go.mod has no module directive")
	}
	if f.Module.Mod.Path != modulePath {
		return "", fmt.Errorf("go.mod declares module %q, but the module is uploaded as %q", f.Module.Mod.Path, modulePath)
	}
	return content, nil
}
