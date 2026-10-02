package gomodhosted

import (
	"archive/zip"
	"fmt"
	"io"

	modzip "golang.org/x/mod/zip"
)

// readGoModFromZip opens zipPath (already validated by
// golang.org/x/mod/zip.CheckZip) and returns the content of
// "<module>@<version>/go.mod" — a real module zip is required to place
// it there if it has one at all (see the golang.org/x/mod/zip package
// doc: "go.mod... must be named go.mod, not any other case. Files named
// go.mod are not allowed in any other directory."). A module with no
// go.mod at all is rejected: real GOPROXY-served modules always have
// one (every module.Version served by proxy.golang.org does), and
// downstream tooling that fetches this module's .mod route needs real
// content to parse.
func readGoModFromZip(zipPath, modulePath, version string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("open validated zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	want := modulePath + "@" + version + "/go.mod"
	for _, f := range zr.File {
		if f.Name != want {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("open go.mod: %w", err)
		}
		defer func() { _ = rc.Close() }()

		// CheckZip bounds the declared size and archive/zip the inflated
		// bytes to it; the limit keeps the bound local.
		content, err := io.ReadAll(io.LimitReader(rc, modzip.MaxGoMod+1))
		if err != nil {
			return "", fmt.Errorf("read go.mod: %w", err)
		}
		if len(content) > modzip.MaxGoMod {
			return "", fmt.Errorf("go.mod too large (max size is %d bytes)", modzip.MaxGoMod)
		}
		return string(content), nil
	}
	return "", fmt.Errorf("no go.mod found at %s", want)
}
