// Package debfiletest builds .deb files for tests: well-formed ones and the
// malformed shapes the reader has to refuse.
package debfiletest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// Options describes a package to build. Zero values give a small valid
// package named hello at version 1.0-1 for amd64, with a gzip control archive.
type Options struct {
	Package, Version, Arch string
	// Control, when not empty, replaces the generated control file.
	Control string
	// ExtraFields are appended to the generated control file, one per line.
	ExtraFields []string
	// Compression of the control and data tars: "gz" (default), "xz", "zst"
	// or "none".
	Compression string
	// ControlName and DataName replace the ar member names.
	ControlName, DataName string
	// DataPayload is the content of the one file in the data tar.
	DataPayload string
	// OmitData and OmitBinary leave out those members.
	OmitData, OmitBinary bool
	// BinaryMarker replaces the content of debian-binary.
	BinaryMarker string
}

// ControlFile returns the control file Build writes for o.
func ControlFile(o Options) string {
	if o.Control != "" {
		return o.Control
	}
	pkg, ver, arch := or(o.Package, "hello"), or(o.Version, "1.0-1"), or(o.Arch, "amd64")
	var b strings.Builder
	fmt.Fprintf(&b, "Package: %s\nVersion: %s\nArchitecture: %s\nMaintainer: Test <test@example.test>\n", pkg, ver, arch)
	b.WriteString("Installed-Size: 12\nSection: utils\nPriority: optional\n")
	fmt.Fprintf(&b, "Description: %s test package\n Longer text of the description.\n .\n Second paragraph.\n", pkg)
	for _, f := range o.ExtraFields {
		b.WriteString(f + "\n")
	}
	return b.String()
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func tarOf(name, content string) []byte {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	return buf.Bytes()
}

func compress(kind string, data []byte) (ext string, out []byte) {
	var buf bytes.Buffer
	switch kind {
	case "", "gz":
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(data)
		_ = w.Close()
		return ".gz", buf.Bytes()
	case "xz":
		w, _ := xz.NewWriter(&buf)
		_, _ = w.Write(data)
		_ = w.Close()
		return ".xz", buf.Bytes()
	case "zst":
		w, _ := zstd.NewWriter(&buf)
		_, _ = w.Write(data)
		_ = w.Close()
		return ".zst", buf.Bytes()
	}
	return "", data
}

// dataTar is the payload archive: the directories and the one file dpkg
// needs to install, as a real package carries them.
func dataTar(content string) []byte {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, dir := range []string{"./", "./opt/", "./opt/kurra/"} {
		_ = w.WriteHeader(&tar.Header{Name: dir, Mode: 0o755, Typeflag: tar.TypeDir})
	}
	_ = w.WriteHeader(&tar.Header{Name: "./opt/kurra/README", Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	return buf.Bytes()
}

// Member is one ar member.
type Member struct {
	Name string
	Data []byte
}

// AR assembles an ar archive.
func AR(members ...Member) []byte {
	var buf bytes.Buffer
	buf.WriteString("!<arch>\n")
	for _, m := range members {
		fmt.Fprintf(&buf, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.Name, 0, 0, 0, "100644", len(m.Data))
		buf.Write(m.Data)
		if len(m.Data)%2 == 1 {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

// Build returns the bytes of a .deb.
func Build(o Options) []byte {
	var members []Member
	if !o.OmitBinary {
		members = append(members, Member{"debian-binary", []byte(or(o.BinaryMarker, "2.0\n"))})
	}
	ext, control := compress(o.Compression, tarOf("./control", ControlFile(o)))
	members = append(members, Member{or(o.ControlName, "control.tar"+ext), control})
	if !o.OmitData {
		dext, data := compress(o.Compression, dataTar(or(o.DataPayload, "hello\n")))
		members = append(members, Member{or(o.DataName, "data.tar"+dext), data})
	}
	return AR(members...)
}

// Gzip compresses data.
func Gzip(data []byte) []byte {
	_, out := compress("gz", data)
	return out
}

// Tar returns a tar archive with one file.
func Tar(name, content string) []byte { return tarOf(name, content) }
