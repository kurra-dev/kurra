package debfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// maxSkippedBytes bounds what ReadControlFile reads past while looking for the
// control member, which only matters for a package that puts its data member
// first.
const maxSkippedBytes = 64 << 20

// ReadControlFile returns the control file of a .deb read from r in one pass,
// without needing its size. It stops reading as soon as the control file is
// found, which for a package built the usual way (control archive before data
// archive) is within the first few kilobytes.
//
// Unlike Parse it checks nothing about the package: it is for naming a package
// someone else published. A package it cannot read is an error wrapping
// ErrInvalid.
func ReadControlFile(r io.Reader) ([]byte, error) {
	const magic = "!<arch>\n"
	head := make([]byte, len(magic))
	if _, err := io.ReadFull(r, head); err != nil || string(head) != magic {
		return nil, invalid("not an ar archive")
	}
	var skipped int64
	for n := 0; ; n++ {
		if n >= maxMembers {
			return nil, invalid("no control archive in the first %d members", maxMembers)
		}
		hdr := make([]byte, arHeaderSize)
		if _, err := io.ReadFull(r, hdr); err != nil {
			return nil, invalid("the archive ends before a control archive")
		}
		if hdr[58] != '`' || hdr[59] != '\n' {
			return nil, invalid("bad member header")
		}
		name := strings.TrimRight(strings.TrimRight(string(hdr[:16]), " "), "/")
		size, err := strconv.ParseInt(strings.TrimSpace(string(hdr[48:58])), 10, 64)
		if err != nil || size < 0 {
			return nil, invalid("bad member size")
		}
		padded := size + size%2

		if strings.HasPrefix(name, "control.tar") {
			if size > maxControlArchive {
				return nil, invalid("the control archive is larger than %d bytes", maxControlArchive)
			}
			raw := make([]byte, size)
			if _, err := io.ReadFull(r, raw); err != nil {
				return nil, invalid("the archive ends inside the control archive")
			}
			dec, err := decompressor(name, bytes.NewReader(raw))
			if err != nil {
				return nil, invalid("the control archive cannot be decompressed: %v", err)
			}
			if c, ok := dec.(io.Closer); ok {
				defer func() { _ = c.Close() }()
			}
			return controlFromTar(&boundedReader{r: dec, left: maxControlTar})
		}

		skipped += padded
		if skipped > maxSkippedBytes {
			return nil, invalid("no control archive in the first %d bytes", maxSkippedBytes)
		}
		if _, err := io.CopyN(io.Discard, r, padded); err != nil {
			if errors.Is(err, io.EOF) {
				return nil, invalid("the archive ends before a control archive")
			}
			return nil, fmt.Errorf("debfile: read package: %w", err)
		}
	}
}

// ControlNames returns the package name in a control file and the names the
// package provides, in that order, leaving out versions. The control file is
// read leniently: only the Package and Provides fields matter. It is an error
// wrapping ErrInvalid when there is no Package field.
func ControlNames(control []byte) ([]string, error) {
	var (
		pkg      string
		provides strings.Builder
		current  string
	)
	for _, line := range strings.Split(string(control), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			if pkg != "" {
				break
			}
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if current == "provides" {
				provides.WriteString(" " + strings.TrimSpace(line))
			}
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			current = ""
			continue
		}
		current = strings.ToLower(strings.TrimSpace(name))
		switch current {
		case "package":
			if pkg == "" {
				pkg = strings.TrimSpace(value)
			}
		case "provides":
			provides.WriteString(" " + strings.TrimSpace(value))
		}
	}
	if pkg == "" {
		return nil, invalid("the control file has no Package field")
	}
	names := []string{pkg}
	for _, entry := range strings.FieldsFunc(provides.String(), func(r rune) bool { return r == ',' }) {
		entry = strings.TrimSpace(entry)
		// Each entry is a name, optionally followed by (= version); the
		// architecture qualifier of a multiarch name is part of the name.
		if i := strings.IndexAny(entry, " \t("); i >= 0 {
			entry = entry[:i]
		}
		if i := strings.Index(entry, ":"); i >= 0 {
			entry = entry[:i]
		}
		if entry != "" {
			names = append(names, entry)
		}
	}
	return names, nil
}
