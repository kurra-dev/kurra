// Package rpmheader reads an uploaded .rpm's lead, signature header and
// main header (never its payload) through github.com/sassoftware/go-rpmutils,
// behind the guards that library lacks: a size pre-check before it
// allocates, panic recovery around every call into it, and length-checked
// zipping of its raw parallel arrays.
package rpmheader

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	rpmutils "github.com/sassoftware/go-rpmutils"
)

// ErrInvalid wraps every rejection of a malformed or hostile rpm,
// including a panic recovered from inside the library.
var ErrInvalid = errors.New("invalid rpm")

const (
	leadSize    = 96
	introSize   = 16
	indexSize   = 16
	leadMagic   = 0xedabeedb
	headerMagic = 0x8eade801
)

// rpm's own header bounds (rpm header.cc hdrblobVerifyLengths).
var headerLimits = [2]struct{ entries, data uint64 }{
	{entries: 32, data: 64 << 20},       // signature header
	{entries: 0xffff, data: 0x0fffffff}, // main header
}

// Header tags (rpm rpmtag.h).
const (
	tagEpoch         = 1003
	tagSummary       = 1004
	tagDescription   = 1005
	tagBuildTime     = 1006
	tagVendor        = 1011
	tagLicense       = 1014
	tagPackager      = 1015
	tagURL           = 1020
	tagOldFilenames  = 1027
	tagSourceRPM     = 1044
	tagFileSizes     = 1028
	tagFileModes     = 1030
	tagFileDigests   = 1035
	tagFileLinkTos   = 1036
	tagFileFlags     = 1037
	tagArchiveSize   = 1046
	tagChangelogTime = 1080
	tagChangelogName = 1081
	tagChangelogText = 1082
	tagDirIndexes    = 1116
	tagBasenames     = 1117
	tagDirnames      = 1118
	tagLongFileSizes = 5008
	tagRPMFormat     = 5114
	// go-rpmutils reads tags below 1000, and 16384+tag, from the
	// signature header.
	sigLongArchive = 271
	sigPayloadSize = 16384 + 1007
)

// Dependency flag bits (rpm rpmds.h).
const (
	FlagLess    = 1 << 1
	FlagGreater = 1 << 2
	FlagEqual   = 1 << 3
	FlagRpmlib  = 1 << 24
)

// Dependency is one entry of a name/flags/version tag triple. Version is
// the raw [epoch:]version[-release] string.
type Dependency struct {
	Name    string
	Flags   uint32
	Version string
}

// EVR splits Version into epoch, version and release; a non-numeric
// epoch reads as 0.
func (d Dependency) EVR() (epoch int, version, release string) {
	v := d.Version
	if e, rest, ok := strings.Cut(v, ":"); ok {
		epoch, v = parseEpoch(e), rest
	}
	version, release, _ = strings.Cut(v, "-")
	return epoch, version, release
}

func parseEpoch(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' || n > 1<<30 {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// File is one entry of the header's file list.
type File struct {
	Path   string
	Mode   uint32
	Flags  uint32
	Size   uint64
	Digest string
	LinkTo string
}

// ChangelogEntry is one %changelog entry, in header order.
type ChangelogEntry struct {
	Time   int64
	Author string
	Text   string
}

// Package is what kurra reads from an rpm's headers.
type Package struct {
	Name        string
	Epoch       int
	Version     string
	Release     string
	Arch        string
	Summary     string
	Description string
	License     string
	Vendor      string
	Packager    string
	URL         string
	// SourceRPM is the file name of the source package it was built from.
	SourceRPM string
	BuildTime time.Time
	// Format is the RPMFORMAT tag (6 on v6 packages), else 4.
	Format        int
	InstalledSize uint64
	// ArchiveSize is the uncompressed payload size; 0 when the package
	// doesn't record it (v6), as createrepo_c reports.
	ArchiveSize uint64
	// HeaderStart and HeaderEnd are the main header's byte range in the
	// file (createrepo_c's rpm:header-range).
	HeaderStart, HeaderEnd int64

	Provides, Requires, Conflicts, Obsoletes    []Dependency
	Recommends, Suggests, Supplements, Enhances []Dependency
	Files                                       []File
	Changelog                                   []ChangelogEntry
	Signatures                                  []Signature
}

// Parse reads the rpm in r (size bytes long). Every rejection, including
// a recovered library panic, wraps ErrInvalid.
func Parse(r io.ReaderAt, size int64) (*Package, error) {
	hdr, err := readHeader(r, size)
	if err != nil {
		return nil, err
	}
	var p *Package
	err = guard(func() error {
		var err error
		p, err = extract(hdr)
		return err
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// readHeader runs the pre-check and then the library's header reader.
func readHeader(r io.ReaderAt, size int64) (*rpmutils.RpmHeader, error) {
	if err := precheck(r, size); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var hdr *rpmutils.RpmHeader
	err := guard(func() error {
		var err error
		hdr, err = rpmutils.ReadHeader(io.NewSectionReader(r, 0, size))
		return err
	})
	if err != nil {
		return nil, err
	}
	return hdr, nil
}

// guard runs fn, mapping an error or a panic to ErrInvalid. The library
// indexes header data with unvalidated offsets and counts, so a hostile
// header can panic it (parser report §1); every such panic happens before
// any allocation sized by the hostile value.
func guard(fn func() error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%w: malformed rpm header", ErrInvalid)
		}
	}()
	if err := fn(); err != nil {
		if errors.Is(err, ErrInvalid) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// precheck bounds both header intros by rpm's own limits and by the file
// size before the library allocates from them (it sizes its index and
// data buffers straight from the intro: 4 GiB from a 233-byte file).
func precheck(r io.ReaderAt, size int64) error {
	var lead [4]byte
	if _, err := r.ReadAt(lead[:], 0); err != nil {
		return errors.New("file too short for an rpm lead")
	}
	if binary.BigEndian.Uint32(lead[:]) != leadMagic {
		return errors.New("not an rpm file")
	}
	off := int64(leadSize)
	for i, lim := range headerLimits {
		var intro [introSize]byte
		if off+introSize > size {
			return fmt.Errorf("truncated header %d", i)
		}
		if _, err := r.ReadAt(intro[:], off); err != nil {
			return fmt.Errorf("read header %d: %v", i, err)
		}
		if binary.BigEndian.Uint32(intro[0:]) != headerMagic {
			return fmt.Errorf("bad magic for header %d", i)
		}
		entries := uint64(binary.BigEndian.Uint32(intro[8:]))
		data := uint64(binary.BigEndian.Uint32(intro[12:]))
		if entries > lim.entries || data > lim.data {
			return fmt.Errorf("header %d exceeds rpm's size limits", i)
		}
		n := introSize + entries*indexSize + data
		if i == 0 {
			n += (8 - data%8) % 8
		}
		if uint64(off)+n > uint64(size) { //nolint:gosec // off and size are non-negative
			return fmt.Errorf("header %d runs past the end of the file", i)
		}
		off += int64(n) //nolint:gosec // bounded by size above
	}
	return nil
}

func extract(hdr *rpmutils.RpmHeader) (*Package, error) {
	nevra, err := hdr.GetNEVRA()
	if err != nil {
		return nil, err
	}
	if nevra.Name == "" || nevra.Version == "" || nevra.Release == "" || nevra.Arch == "" {
		return nil, errors.New("rpm header is missing name/version/release/architecture")
	}
	p := &Package{
		Name:    nevra.Name,
		Version: nevra.Version,
		Release: nevra.Release,
		Arch:    nevra.Arch,
		Format:  4,
	}
	if p.Epoch, err = optUint(hdr, tagEpoch, 1<<31-1); err != nil {
		return nil, err
	}
	for tag, dst := range map[int]*string{
		tagSummary: &p.Summary, tagDescription: &p.Description, tagLicense: &p.License,
		tagVendor: &p.Vendor, tagPackager: &p.Packager, tagURL: &p.URL, tagSourceRPM: &p.SourceRPM,
	} {
		if *dst, err = optString(hdr, tag); err != nil {
			return nil, err
		}
	}
	buildTime, err := optUint(hdr, tagBuildTime, 1<<63-1)
	if err != nil {
		return nil, err
	}
	p.BuildTime = time.Unix(int64(buildTime), 0)
	if format, err := optUint(hdr, tagRPMFormat, 1<<31-1); err != nil {
		return nil, err
	} else if format != 0 {
		p.Format = format
	}
	if p.InstalledSize, err = firstUint64(hdr, rpmutils.LONGSIZE, rpmutils.SIZE); err != nil {
		return nil, err
	}
	if p.ArchiveSize, err = firstUint64(hdr, sigLongArchive, sigPayloadSize, tagArchiveSize); err != nil {
		return nil, err
	}
	rng := hdr.GetRange()
	p.HeaderStart, p.HeaderEnd = int64(rng.Start), int64(rng.End)

	for _, d := range []struct {
		dst                   *[]Dependency
		name, flags, versions int
	}{
		{&p.Provides, rpmutils.PROVIDENAME, rpmutils.PROVIDEFLAGS, rpmutils.PROVIDEVERSION},
		{&p.Requires, rpmutils.REQUIRENAME, rpmutils.REQUIREFLAGS, rpmutils.REQUIREVERSION},
		{&p.Conflicts, 1054, 1053, 1055},
		{&p.Obsoletes, 1090, 1114, 1115},
		{&p.Recommends, 5046, 5048, 5047},
		{&p.Suggests, 5049, 5051, 5050},
		{&p.Supplements, 5052, 5054, 5053},
		{&p.Enhances, 5055, 5057, 5056},
	} {
		if *d.dst, err = dependencies(hdr, d.name, d.flags, d.versions); err != nil {
			return nil, err
		}
	}
	if p.Files, err = files(hdr); err != nil {
		return nil, err
	}
	if p.Changelog, err = changelog(hdr); err != nil {
		return nil, err
	}
	p.Signatures = signatures(hdr)
	return p, nil
}

func isNoSuchTag(err error) bool {
	var nst rpmutils.NoSuchTagError
	return errors.As(err, &nst)
}

// optStrings returns nil for an absent tag.
func optStrings(hdr *rpmutils.RpmHeader, tag int) ([]string, error) {
	v, err := hdr.GetStrings(tag)
	if isNoSuchTag(err) {
		return nil, nil
	}
	return v, err
}

// optString returns the first value (the C locale for i18n strings).
func optString(hdr *rpmutils.RpmHeader, tag int) (string, error) {
	v, err := optStrings(hdr, tag)
	if err != nil || len(v) == 0 {
		return "", err
	}
	return v[0], nil
}

func optUint64s(hdr *rpmutils.RpmHeader, tag int) ([]uint64, error) {
	v, err := hdr.GetUint64s(tag)
	if isNoSuchTag(err) {
		return nil, nil
	}
	return v, err
}

func optUint(hdr *rpmutils.RpmHeader, tag int, limit uint64) (int, error) {
	v, err := optUint64s(hdr, tag)
	if err != nil || len(v) == 0 {
		return 0, err
	}
	if v[0] > limit {
		return 0, fmt.Errorf("tag %d out of range", tag)
	}
	return int(v[0]), nil //nolint:gosec // bounded by limit
}

// firstUint64 returns the first value of the first present tag, else 0.
func firstUint64(hdr *rpmutils.RpmHeader, tags ...int) (uint64, error) {
	for _, tag := range tags {
		v, err := optUint64s(hdr, tag)
		if err != nil {
			return 0, err
		}
		if len(v) > 0 {
			return v[0], nil
		}
	}
	return 0, nil
}

func dependencies(hdr *rpmutils.RpmHeader, nameTag, flagsTag, versionTag int) ([]Dependency, error) {
	names, err := optStrings(hdr, nameTag)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	flags, err := optUint64s(hdr, flagsTag)
	if err != nil {
		return nil, err
	}
	versions, err := optStrings(hdr, versionTag)
	if err != nil {
		return nil, err
	}
	if len(flags) != len(names) || len(versions) != len(names) {
		return nil, fmt.Errorf("tag %d: %d names, %d flags, %d versions", nameTag, len(names), len(flags), len(versions))
	}
	out := make([]Dependency, len(names))
	for i := range names {
		out[i] = Dependency{Name: names[i], Flags: uint32(flags[i]), Version: versions[i]} //nolint:gosec // rpm flags are 32-bit
	}
	return out, nil
}

func files(hdr *rpmutils.RpmHeader) ([]File, error) {
	paths, err := optStrings(hdr, tagOldFilenames)
	if err != nil {
		return nil, err
	}
	if paths == nil {
		if paths, err = splicedPaths(hdr); err != nil || paths == nil {
			return nil, err
		}
	}
	n := len(paths)
	modes, err := optUint64s(hdr, tagFileModes)
	if err != nil {
		return nil, err
	}
	flags, err := optUint64s(hdr, tagFileFlags)
	if err != nil {
		return nil, err
	}
	sizes, err := optUint64s(hdr, tagLongFileSizes)
	if err != nil {
		return nil, err
	}
	if sizes == nil {
		if sizes, err = optUint64s(hdr, tagFileSizes); err != nil {
			return nil, err
		}
	}
	digests, err := optStrings(hdr, tagFileDigests)
	if err != nil {
		return nil, err
	}
	links, err := optStrings(hdr, tagFileLinkTos)
	if err != nil {
		return nil, err
	}
	if len(modes) != n || len(flags) != n || len(sizes) != n || len(digests) != n || len(links) != n {
		return nil, fmt.Errorf("file arrays disagree on the number of files (%d paths)", n)
	}
	out := make([]File, n)
	for i := range paths {
		out[i] = File{
			Path:   paths[i],
			Mode:   uint32(modes[i]), //nolint:gosec // rpm file modes are 16-bit
			Flags:  uint32(flags[i]), //nolint:gosec // rpm file flags are 32-bit
			Size:   sizes[i],
			Digest: digests[i],
			LinkTo: links[i],
		}
	}
	return out, nil
}

// splicedPaths joins BASENAMES with DIRNAMES[DIRINDEXES]; nil when the
// package has no files.
func splicedPaths(hdr *rpmutils.RpmHeader) ([]string, error) {
	bases, err := optStrings(hdr, tagBasenames)
	if err != nil || bases == nil {
		return nil, err
	}
	dirs, err := optStrings(hdr, tagDirnames)
	if err != nil {
		return nil, err
	}
	idx, err := optUint64s(hdr, tagDirIndexes)
	if err != nil {
		return nil, err
	}
	if len(idx) != len(bases) {
		return nil, fmt.Errorf("%d basenames, %d dirindexes", len(bases), len(idx))
	}
	out := make([]string, len(bases))
	for i, b := range bases {
		if idx[i] >= uint64(len(dirs)) {
			return nil, fmt.Errorf("dirindex %d out of range", idx[i])
		}
		out[i] = dirs[idx[i]] + b
	}
	return out, nil
}

func changelog(hdr *rpmutils.RpmHeader) ([]ChangelogEntry, error) {
	times, err := optUint64s(hdr, tagChangelogTime)
	if err != nil || times == nil {
		return nil, err
	}
	names, err := optStrings(hdr, tagChangelogName)
	if err != nil {
		return nil, err
	}
	texts, err := optStrings(hdr, tagChangelogText)
	if err != nil {
		return nil, err
	}
	if len(names) != len(times) || len(texts) != len(times) {
		return nil, fmt.Errorf("changelog: %d times, %d names, %d texts", len(times), len(names), len(texts))
	}
	out := make([]ChangelogEntry, len(times))
	for i := range times {
		out[i] = ChangelogEntry{Time: int64(times[i]), Author: names[i], Text: texts[i]} //nolint:gosec // rpm changelog times are 32-bit
	}
	return out, nil
}
