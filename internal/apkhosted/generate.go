package apkhosted

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
)

// indexContent is a generated index content segment, the bytes a signature
// covers.
type indexContent struct {
	data   []byte
	sha256 string
}

// buildIndex renders the content segment of a repository's APKINDEX from the
// packages it lists. Each stanza is the one stored with its package, so the
// checksum a client verifies is that of the uploaded file. The output is
// deterministic: the same list always gives the same bytes.
func buildIndex(ref apkpackage.RepoRef, listed []apkpackage.Package) (indexContent, error) {
	entries := make([]apkfile.IndexEntry, len(listed))
	for i, p := range listed {
		entries[i] = p.Entry
		entries[i].Checksum = p.Checksum
		entries[i].Size = p.SizeBytes
	}
	data, err := apkfile.WriteIndex(entries, ref.String())
	if err != nil {
		return indexContent{}, err
	}
	sum := sha256.Sum256(data)
	return indexContent{data: data, sha256: hex.EncodeToString(sum[:])}, nil
}
