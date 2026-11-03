package fakeup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha1" //nolint:gosec // npm's shasum field is SHA-1
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An npm package is generated from its name: one version, 1.0.0, unless the
// name holds "-v<n>" (n versions, 1.0.0 to 1.0.<n-1>), a tarball of the
// host's padding unless it holds "-s<bytes>", and dist.integrity unless it
// holds "-noint".
var (
	npmSizeRe     = regexp.MustCompile(`-s(\d+)`)
	npmVersionsRe = regexp.MustCompile(`-v(\d+)`)
)

const defaultNpmPadding = 32 << 10

type npmTarball struct {
	size   int64
	shasum string
	sri    string
}

func npmPadding(name string, cfg HostConfig) int64 {
	if m := npmSizeRe.FindStringSubmatch(name); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n >= 0 && n <= MaxBlobSize {
			return n
		}
	}
	if cfg.NpmTarballBytes > 0 {
		return cfg.NpmTarballBytes
	}
	return defaultNpmPadding
}

func npmVersions(name string) []string {
	n := 1
	if m := npmVersionsRe.FindStringSubmatch(name); m != nil {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 && v <= 1000 {
			n = v
		}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = "1.0." + strconv.Itoa(i)
	}
	return out
}

var fixedTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// writeTarball writes the package's .tgz: package/package.json and a
// padding file from the shared stream, gzip without compression so the size
// tracks the padding.
func writeTarball(w io.Writer, name, version string, padding int64) error {
	gz, err := gzip.NewWriterLevel(w, gzip.NoCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	pkg, err := json.Marshal(map[string]string{"name": name, "version": version, "license": "MIT", "description": "kindfq generated package"})
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(pkg)), ModTime: fixedTime, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(pkg); err != nil {
		return err
	}
	pad, err := NewBlob("npm:"+name+"@"+version, padding)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: "package/pad.bin", Mode: 0o644, Size: padding, ModTime: fixedTime, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := io.Copy(tw, pad.Reader()); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// tarballMeta generates the tarball once to learn its size and digests.
func (s *State) tarballMeta(host, name, version string, padding int64) (npmTarball, error) {
	key := fmt.Sprintf("%s|%s@%s|%d", host, name, version, padding)
	s.mu.Lock()
	t, ok := s.npmMeta[key]
	s.mu.Unlock()
	if ok {
		return t, nil
	}
	h1, h512, cw := sha1.New(), sha512.New(), &countWriter{} //nolint:gosec // npm's shasum field is SHA-1
	if err := writeTarball(io.MultiWriter(h1, h512, cw), name, version, padding); err != nil {
		return npmTarball{}, err
	}
	t = npmTarball{size: cw.n, shasum: hex.EncodeToString(h1.Sum(nil)), sri: "sha512-" + base64.StdEncoding.EncodeToString(h512.Sum(nil))}
	s.mu.Lock()
	s.npmMeta[key] = t
	s.mu.Unlock()
	return t, nil
}

// packument builds the package document, with tarball URLs on base.
func (s *State) packument(host, base, name string, cfg HostConfig) ([]byte, error) {
	versions := map[string]any{}
	times := map[string]string{"created": fixedTime.Format(time.RFC3339), "modified": fixedTime.Format(time.RFC3339)}
	vs := npmVersions(name)
	padding := npmPadding(name, cfg)
	for _, v := range vs {
		t, err := s.tarballMeta(host, name, v, padding)
		if err != nil {
			return nil, err
		}
		dist := map[string]any{
			"tarball": fmt.Sprintf("%s/%s/-/%s-%s.tgz", base, name, tarballBase(name), v),
			"shasum":  t.shasum,
		}
		// A package named "...-noint..." has no integrity, so kurra may not
		// let a client tail its tarball.
		if !strings.Contains(name, "-noint") {
			dist["integrity"] = t.sri
		}
		versions[v] = map[string]any{"name": name, "version": v, "license": "MIT", "dist": dist}
		times[v] = fixedTime.Format(time.RFC3339)
	}
	return json.Marshal(map[string]any{
		"name":      name,
		"dist-tags": map[string]string{"latest": vs[len(vs)-1]},
		"versions":  versions,
		"time":      times,
		"license":   "MIT",
	})
}

// tarballBase is the file-name part of a (possibly scoped) package name.
func tarballBase(name string) string {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '/' {
			return name[i+1:]
		}
	}
	return name
}
