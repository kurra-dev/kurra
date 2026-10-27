package rubygemshosted

import (
	"bytes"
	"testing"
)

// TestSecauditMultiMemberMetadataDifferential builds a .gem whose metadata.gz
// is two gzip members. compress/gzip reads them as one stream; Ruby's
// Zlib::GzipReader#read stops at the end of the first member. The second member
// here supplies a platform the first does not carry.
func TestSecauditMultiMemberMetadataDifferential(t *testing.T) {
	first := "--- !ruby/object:Gem::Specification\nname: acme-foo\nversion: !ruby/object:Gem::Version\n  version: 1.0.0\n"
	second := "platform: java\ndependencies: []\n"

	var gem []byte
	gem = append(gem, tarEntry("metadata.gz", '0', append(gz(first), gz(second)...))...)
	gem = append(gem, tarEntry("data.tar.gz", '0', gz("x"))...)
	gem = append(gem, make([]byte, 1024)...)

	parsed, err := readGem(bytes.NewReader(gem))
	if err == nil {
		// Red until readGem refuses a metadata.gz or data.tar.gz that is more
		// than one gzip member (gzip.Reader.Multistream(false) then a check for
		// trailing bytes).
		t.Errorf("readGem accepted a two-member metadata.gz and read platform %q", parsed.version.Platform)
	}
}
