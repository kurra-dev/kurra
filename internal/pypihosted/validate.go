package pypihosted

import (
	"archive/zip"
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// maxMetadataBytes caps the METADATA read out of a wheel, as PyPI does.
const maxMetadataBytes = 10 << 20

// uploadError is a rejected upload: the status and the plain-text message
// twine prints.
type uploadError struct {
	status  int
	message string
}

func (e *uploadError) Error() string { return e.message }

func badRequest(format string, args ...any) *uploadError {
	return &uploadError{status: http.StatusBadRequest, message: fmt.Sprintf(format, args...)}
}

// projectNamePattern is a valid project name before normalization
// (https://packaging.python.org/en/latest/specifications/name-normalization/).
var projectNamePattern = regexp.MustCompile(`(?i)^([a-z0-9]|[a-z0-9][a-z0-9._-]*[a-z0-9])$`)

// validateProjectName returns the PEP 503 form of name.
func validateProjectName(name string) (string, *uploadError) {
	if !projectNamePattern.MatchString(name) {
		return "", badRequest("Invalid project name %q: start and end with a letter or number and use only letters, numbers, '.', '-' and '_'. See https://packaging.python.org/specifications/name-normalization/", name)
	}
	return pypipackage.NormalizeName(name), nil
}

// validateVersion returns the canonical form of a PEP 440 version.
func validateVersion(version string) (string, *uploadError) {
	key, err := tombstones.CanonicalVersion(ecosystem.PyPI, version)
	if err != nil {
		return "", badRequest("Invalid version %q: it must be a PEP 440 version. See https://packaging.python.org/specifications/version-specifiers/", version)
	}
	return key, nil
}

// distribution is a filename parsed against the project and version an
// upload declared.
type distribution struct {
	// metadataPath is the wheel's METADATA path inside the archive.
	metadataPath string
	// pythonTag is a wheel's python tag ("py3", "cp311", "py2.py3").
	pythonTag string
}

// parseDistribution checks filename against filetype, the project and the
// version, the way PyPI does: the extension, the filename grammar, and that
// the normalized project name and the version are what the filename starts
// with.
func parseDistribution(filename, filetype, normalizedName, canonicalVersion string) (distribution, *uploadError) {
	if filename == "" || len(filename) > 255 || strings.ContainsAny(filename, "/\\\x00") || strings.Contains(filename, "..") {
		return distribution{}, badRequest("Invalid filename %q", filename)
	}
	versionMatches := func(v string) bool {
		for _, candidate := range []string{v, strings.ReplaceAll(v, "_", "-")} {
			if key, err := tombstones.CanonicalVersion(ecosystem.PyPI, candidate); err == nil && key == canonicalVersion {
				return true
			}
		}
		return false
	}

	switch filetype {
	case pypipackage.FileTypeWheel:
		base, ok := strings.CutSuffix(filename, ".whl")
		if !ok {
			return distribution{}, badRequest("Invalid file extension for a bdist_wheel upload: %q must end in .whl", filename)
		}
		parts := strings.Split(base, "-")
		if len(parts) != 5 && len(parts) != 6 {
			return distribution{}, badRequest("Invalid wheel filename %q: it must be {distribution}-{version}(-{build})?-{python}-{abi}-{platform}.whl", filename)
		}
		if pypipackage.NormalizeName(parts[0]) != normalizedName {
			return distribution{}, badRequest("Start filename for %q with %q.", filename, normalizedName)
		}
		if !versionMatches(parts[1]) {
			return distribution{}, badRequest("Filename %q does not match the version of the upload.", filename)
		}
		return distribution{
			metadataPath: parts[0] + "-" + parts[1] + ".dist-info/METADATA",
			pythonTag:    parts[len(parts)-3],
		}, nil

	case pypipackage.FileTypeSdist:
		base, ok := strings.CutSuffix(filename, ".tar.gz")
		if !ok {
			base, ok = strings.CutSuffix(filename, ".zip")
		}
		if !ok {
			return distribution{}, badRequest("Invalid file extension for an sdist upload: %q must end in .tar.gz or .zip", filename)
		}
		// The name part may itself contain '-' (it is only normalized
		// loosely in sdist names), so any split that fits is accepted.
		for i := strings.LastIndex(base, "-"); i > 0; i = strings.LastIndex(base[:i], "-") {
			if pypipackage.NormalizeName(base[:i]) == normalizedName && versionMatches(base[i+1:]) {
				return distribution{}, nil
			}
		}
		return distribution{}, badRequest("Start filename for %q with %q and name the version of the upload.", filename, normalizedName)
	}
	return distribution{}, badRequest("Invalid filetype %q: use sdist or bdist_wheel", filetype)
}

// checkPyVersion applies PyPI's pyversion rules: "source" for an sdist, and
// for a wheel one of the python tags of its filename.
func checkPyVersion(filetype, pyversion, wheelPythonTag string) *uploadError {
	if filetype == pypipackage.FileTypeSdist {
		if pyversion != "source" {
			return badRequest("Use 'source' as Python version for an sdist.")
		}
		return nil
	}
	if pyversion == "" {
		return badRequest("Python version is required for binary distribution uploads.")
	}
	if pyversion != wheelPythonTag {
		for _, tag := range strings.Split(wheelPythonTag, ".") {
			if tag == pyversion {
				return nil
			}
		}
		return badRequest("Python version %q is not one of the python tags of the wheel filename (%s).", pyversion, wheelPythonTag)
	}
	return nil
}

// readWheelMetadata returns the METADATA at the wheel's exact dist-info path
// (capped at maxMetadataBytes). An archive without it is rejected: a wheel
// without core metadata is not installable.
func readWheelMetadata(f *os.File, size int64, path string) ([]byte, *uploadError) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return nil, badRequest("Invalid wheel: not a zip archive (%v)", err)
	}
	var found *zip.File
	for _, entry := range zr.File {
		if entry.Name != path {
			continue
		}
		// Installers resolve a repeated name to the last entry, kurra would
		// otherwise read the first.
		if found != nil {
			return nil, badRequest("Invalid wheel: it contains %s more than once", path)
		}
		found = entry
	}
	if found == nil {
		return nil, badRequest("Invalid wheel: it does not contain %s", path)
	}
	if found.UncompressedSize64 > maxMetadataBytes {
		return nil, badRequest("The METADATA file of the wheel is larger than %d bytes.", maxMetadataBytes)
	}
	rc, err := found.Open()
	if err != nil {
		return nil, badRequest("Invalid wheel: cannot read %s (%v)", path, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxMetadataBytes+1))
	if err != nil {
		return nil, badRequest("Invalid wheel: cannot read %s (%v)", path, err)
	}
	if len(data) > maxMetadataBytes {
		return nil, badRequest("The METADATA file of the wheel is larger than %d bytes.", maxMetadataBytes)
	}
	return data, nil
}

// requiresPython reads the Requires-Python header of core metadata (an
// RFC 822 style header block ending at the first blank line).
func requiresPython(metadata []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(metadata))
	sc.Buffer(make([]byte, 0, 64<<10), maxMetadataBytes)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			return ""
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, "Requires-Python") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// checkClientDigests requires at least one of the digest fields and every
// one sent to equal the digest computed from the received bytes.
func checkClientDigests(value func(string) string, sha256Hex, md5Hex, blake2bHex string) *uploadError {
	checks := []struct{ field, got, want string }{
		{"sha256_digest", value("sha256_digest"), sha256Hex},
		{"md5_digest", value("md5_digest"), md5Hex},
		{"blake2_256_digest", value("blake2_256_digest"), blake2bHex},
	}
	sent := 0
	for _, c := range checks {
		if c.got == "" {
			continue
		}
		sent++
		if !strings.EqualFold(c.got, c.want) {
			return badRequest("The %s you provided does not match the digest of the uploaded file.", c.field)
		}
	}
	if sent == 0 {
		return badRequest("Include at least one message digest: sha256_digest, md5_digest or blake2_256_digest.")
	}
	return nil
}
