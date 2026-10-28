package rubygemshosted

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"testing"
)

// tarBlock is one ustar header block for an entry of the given size and type.
func tarBlock(name string, size int, typeflag byte) []byte {
	h := make([]byte, 512)
	copy(h[0:], name)
	copy(h[100:], "0000644\x00")
	copy(h[108:], "0000000\x00")
	copy(h[116:], "0000000\x00")
	copy(h[124:], fmt.Sprintf("%011o\x00", size))
	copy(h[136:], "00000000000\x00")
	copy(h[156:], string([]byte{typeflag}))
	copy(h[257:], "ustar\x0000")
	copy(h[148:], "        ")
	sum := 0
	for _, b := range h {
		sum += int(b)
	}
	copy(h[148:], fmt.Sprintf("%06o\x00 ", sum))
	return h
}

func tarEntry(name string, typeflag byte, data []byte) []byte {
	out := tarBlock(name, len(data), typeflag)
	out = append(out, data...)
	if pad := len(data) % 512; pad != 0 {
		out = append(out, make([]byte, 512-pad)...)
	}
	return out
}

func paxRecord(key, value string) []byte {
	body := " " + key + "=" + value + "\n"
	n := len(body) + 1
	for len(fmt.Sprint(n))+len(body) != n {
		n = len(fmt.Sprint(n)) + len(body)
	}
	return []byte(fmt.Sprintf("%d%s", n, body))
}

func gz(data string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(data))
	_ = w.Close()
	return b.Bytes()
}

func spec(name, version string) string {
	return "--- !ruby/object:Gem::Specification\nname: " + name + "\nversion: !ruby/object:Gem::Version\n  version: " + version + "\nplatform: ruby\ndependencies: []\n"
}

// A PAX "path" record renames an entry for archive/tar but not for RubyGems'
// own reader, so a gem using one is read as two different gems.
func TestReadGemRefusesPaxPathRecord(t *testing.T) {
	var gem []byte
	// Entry the Go reader sees as metadata.gz (decoy name for Ruby).
	gem = append(gem, tarEntry("PaxHeader/a", 'x', paxRecord("path", "metadata.gz"))...)
	gem = append(gem, tarEntry("decoy", '0', gz(spec("acme-foo", "1.0.0")))...)
	// Entry Go sees as a skipped signature member, Ruby as the real metadata.gz.
	gem = append(gem, tarEntry("PaxHeader/b", 'x', paxRecord("path", "metadata.gz.sig"))...)
	gem = append(gem, tarEntry("metadata.gz", '0', gz(spec("rails", "99.0.0")))...)
	gem = append(gem, tarEntry("data.tar.gz", '0', gz("x"))...)
	gem = append(gem, make([]byte, 1024)...)

	parsed, err := readGem(bytes.NewReader(gem))
	if err == nil {
		t.Errorf("readGem accepted a PAX-renamed gem and read identity %q %q", parsed.name, parsed.version.Version)
	}
}

// A GNU long-name entry renames the next entry the same way.
func TestReadGemRefusesGNULongName(t *testing.T) {
	var gem []byte
	gem = append(gem, tarEntry("././@LongLink", 'L', []byte("metadata.gz\x00"))...)
	gem = append(gem, tarEntry("decoy", '0', gz(spec("acme-foo", "1.0.0")))...)
	gem = append(gem, tarEntry("data.tar.gz", '0', gz("x"))...)
	gem = append(gem, make([]byte, 1024)...)

	parsed, err := readGem(bytes.NewReader(gem))
	if err == nil {
		t.Errorf("readGem accepted a GNU long-name gem and read identity %q %q", parsed.name, parsed.version.Version)
	}
}

// metadata.gz of two gzip members is read as one stream by compress/gzip but
// only up to the first member by Ruby's Zlib::GzipReader.
func TestReadGemRefusesMultiMemberMetadata(t *testing.T) {
	first := "--- !ruby/object:Gem::Specification\nname: acme-foo\nversion: !ruby/object:Gem::Version\n  version: 1.0.0\n"
	second := "platform: java\ndependencies: []\n"

	var gem []byte
	gem = append(gem, tarEntry("metadata.gz", '0', append(gz(first), gz(second)...))...)
	gem = append(gem, tarEntry("data.tar.gz", '0', gz("x"))...)
	gem = append(gem, make([]byte, 1024)...)

	parsed, err := readGem(bytes.NewReader(gem))
	if err == nil {
		t.Errorf("readGem accepted a two-member metadata.gz and read platform %q", parsed.version.Platform)
	}
}
