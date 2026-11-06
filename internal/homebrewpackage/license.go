package homebrewpackage

import (
	"context"
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Licenses answers the license of a homebrew artifact that arrives without
// one: a check made from a record that keeps none (the console, a recheck of a
// refusal) rather than from a pull, which carries its bottle's.
type Licenses struct {
	Lookup Lookup
}

// License is the license the map names for art: its bottle's, read by the
// digest its path names, as a pull of it was judged by, or else its formula
// version's. ok is false when the map names none, and for a conflicted
// digest, which has no identity to take one from.
func (l Licenses) License(ctx context.Context, art registry.Artifact) (string, bool, error) {
	if digest, ok := strings.CutPrefix(art.Path, "blobs/"); ok {
		row, found, err := l.Lookup.Bottle(ctx, digest)
		switch {
		case errors.Is(err, ErrConflicted):
			return "", false, nil
		case err != nil:
			return "", false, err
		case found && row.License != "":
			return row.License, true, nil
		}
	}
	if art.Name == "" || art.Version == "" {
		return "", false, nil
	}
	return l.Lookup.License(ctx, art.Name, art.Version)
}
