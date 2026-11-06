package homebrewpackage

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kurra-dev/kurra/internal/homebrewversion"
)

// Formula is one homebrew/core formula's current stable bottles, as the
// signed formula metadata lists them.
type Formula struct {
	Name string
	// Version is <version>[_<revision>].
	Version       string
	Rebuild       int
	VersionScheme int
	// License is the SPDX expression, "" if the formula names none.
	License string
	Bottles []Bottle
}

// Repository is the ghcr.io repository of f's bottles.
func (f Formula) Repository() string { return Repository(f.Name) }

// Tag is the ghcr.io tag of f's current bottle index: <version>[-<rebuild>].
func (f Formula) Tag() string {
	if f.Rebuild > 0 {
		return f.Version + "-" + strconv.Itoa(f.Rebuild)
	}
	return f.Version
}

const coreRootURL = "https://ghcr.io/v2/homebrew/core"

type wireFormula struct {
	Name          string  `json:"name"`
	Tap           string  `json:"tap"`
	Revision      int     `json:"revision"`
	VersionScheme int     `json:"version_scheme"`
	License       *string `json:"license"`
	Versions      struct {
		Stable string `json:"stable"`
	} `json:"versions"`
	Bottle struct {
		Stable *struct {
			Rebuild int    `json:"rebuild"`
			RootURL string `json:"root_url"`
			Files   map[string]struct {
				URL    string `json:"url"`
				Sha256 string `json:"sha256"`
			} `json:"files"`
		} `json:"stable"`
	} `json:"bottle"`
}

// ParseFormulae reads the payload of the signed formula metadata
// (formula.jws.json). It returns the formulae that have bottles, and how many
// entries it skipped because they could not be read whole: a name, version,
// bottle tag or digest of the wrong shape, or a bottle URL that names another
// repository or digest than the formula's.
func ParseFormulae(payload []byte) ([]Formula, int, error) {
	var wire []wireFormula
	if err := json.Unmarshal(payload, &wire); err != nil {
		return nil, 0, fmt.Errorf("homebrew formula metadata: %w", err)
	}
	out := make([]Formula, 0, len(wire))
	skipped := 0
	for _, w := range wire {
		f, ok := formulaOfWire(w)
		switch {
		case !ok:
			skipped++
		case len(f.Bottles) > 0:
			out = append(out, f)
		}
	}
	return out, skipped, nil
}

func formulaOfWire(w wireFormula) (Formula, bool) {
	if w.Tap != "homebrew/core" || !ValidFormula(w.Name) || w.Revision < 0 || w.VersionScheme < 0 {
		return Formula{}, false
	}
	f := Formula{Name: w.Name, Version: w.Versions.Stable, VersionScheme: w.VersionScheme}
	if w.Revision > 0 {
		f.Version += "_" + strconv.Itoa(w.Revision)
	}
	if !homebrewversion.Valid(f.Version) {
		return Formula{}, false
	}
	if w.License != nil {
		f.License = *w.License
	}
	st := w.Bottle.Stable
	if st == nil || len(st.Files) == 0 {
		return f, true
	}
	if st.RootURL != coreRootURL || st.Rebuild < 0 {
		return Formula{}, false
	}
	f.Rebuild = st.Rebuild
	blobs := coreRootURL + "/" + f.Repository()[len(CorePrefix):] + "/blobs/sha256:"
	for tag, file := range st.Files {
		if !bottleTagRe.MatchString(tag) || !sha256Hex.MatchString(file.Sha256) || file.URL != blobs+file.Sha256 {
			return Formula{}, false
		}
		f.Bottles = append(f.Bottles, Bottle{Digest: "sha256:" + file.Sha256, Tag: tag})
	}
	slices.SortFunc(f.Bottles, func(a, b Bottle) int { return strings.Compare(a.Tag, b.Tag) })
	return f, true
}
