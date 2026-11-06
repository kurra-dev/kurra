package homebrewpackage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/kurra-dev/kurra/internal/homebrewversion"
)

// Where a bottle row's identity came from.
const (
	SourceSignedMetadata = "signed_metadata"
	SourceIndex          = "index"
)

// BottleRow is one bottle digest's identity, as the digest map holds it. A
// digest keeps its first identity; a later row that names another one is a
// conflict.
type BottleRow struct {
	Digest     string
	Repository string
	Formula    string
	// Version is <version>[_<revision>].
	Version string
	Rebuild int
	// VersionScheme is nil when unknown: only the signed metadata carries it.
	VersionScheme *int
	// License is "" when unknown.
	License string
	Source  string
	// Tags are the bottle tags the digest is the bottle of.
	Tags []string
}

// Revision is the revision in r's version.
func (r BottleRow) Revision() int {
	v, err := homebrewversion.Parse(r.Version)
	if err != nil {
		return 0
	}
	return v.Revision()
}

// Identity is how a conflict names a row: repository, formula and version.
func (r BottleRow) Identity() string { return r.Repository + " " + r.Formula + "@" + r.Version }

// Rows are f's bottles as map rows, one per digest.
func (f Formula) Rows() []BottleRow {
	scheme := f.VersionScheme
	return bottleRows(f.Bottles, BottleRow{
		Repository: f.Repository(), Formula: f.Name, Version: f.Version, Rebuild: f.Rebuild,
		VersionScheme: &scheme, License: f.License, Source: SourceSignedMetadata,
	})
}

// Rows are ix's bottles as map rows, one per digest, for the repository it
// was fetched from.
func (ix Index) Rows(repository string) []BottleRow {
	return bottleRows(ix.Bottles, BottleRow{
		Repository: repository, Formula: ix.Formula, Version: ix.Version, Rebuild: ix.Rebuild,
		License: ix.License, Source: SourceIndex,
	})
}

func bottleRows(bottles []Bottle, identity BottleRow) []BottleRow {
	var out []BottleRow
	at := map[string]int{}
	for _, b := range bottles {
		if i, ok := at[b.Digest]; ok {
			out[i].Tags = append(out[i].Tags, b.Tag)
			continue
		}
		r := identity
		r.Digest, r.Tags = b.Digest, []string{b.Tag}
		at[b.Digest] = len(out)
		out = append(out, r)
	}
	for i := range out {
		slices.Sort(out[i].Tags)
	}
	return out
}

// Conflict is a digest seen with a second identity.
type Conflict struct {
	Digest, Existing, Attempted string
}

// PutResult is what PutBottles did.
type PutResult struct {
	// Inserted counts digests new to the map.
	Inserted int
	// Filled counts rows that gained a licence or version_scheme they lacked.
	Filled int
	// Conflicts are rows refused because their digest has another identity.
	Conflicts []Conflict
}

// Generation is the version of a signed metadata file the deployment last
// verified.
type Generation struct {
	// ContentDigest is sha256:<hex> of the verified payload, which is what
	// tells two generations apart: formulae.brew.sh's origins give the same
	// file different ETag and Last-Modified values.
	ContentDigest string
	ETag          string
	LastModified  time.Time
	VerifiedAt    time.Time
}

// ErrConflicted is returned for a digest seen with two identities: it is
// refused, whichever identity a request names.
var ErrConflicted = errors.New("homebrew bottle digest has conflicting identities")

// Lookup reads the digest map on the request path.
type Lookup interface {
	// Bottle is the identity of the bottle with digest, ok false when the
	// map does not hold it. A conflicted digest is ErrConflicted.
	Bottle(ctx context.Context, digest string) (row BottleRow, ok bool, err error)
	// Formula is the formula whose bottles repository holds and the tag of
	// its current version, from the signed metadata; ok false when the
	// metadata does not name repository.
	Formula(ctx context.Context, repository string) (formula, currentTag string, ok bool, err error)
	// BottleTags are the platform tags the map has bottles for.
	BottleTags(ctx context.Context) ([]string, error)
	// License is the license the map names for formula at version, ok false
	// when no bottle of it names one.
	License(ctx context.Context, formula, version string) (license string, ok bool, err error)
	// Generation is the last generation published for file.
	Generation(ctx context.Context, file string) (Generation, bool, error)
}

// StoredIndex is the bottle index a registry was last served for a tag.
type StoredIndex struct {
	// Digest is sha256:<hex> of Body.
	Digest string
	Body   []byte
	// ETag is what ghcr.io sent with the body, sent back to revalidate it.
	ETag string
	// FetchedAt is when the fetch that got this body started.
	FetchedAt time.Time
	// VerifiedAt is when ghcr.io last confirmed it, with a 200 or a 304:
	// the stored copy's age is measured from it.
	VerifiedAt time.Time
}

// Indexes keeps the bottle indexes each registry was served, so one it has
// answered before can be answered again while ghcr.io cannot be reached.
type Indexes interface {
	// StoredIndex is registryID's stored index for repository's tag.
	StoredIndex(ctx context.Context, registryID, repository, tag string) (StoredIndex, bool, error)
	// PutIndex stores ix as registryID's index for repository's tag, unless
	// a fetch that started later already stored one.
	PutIndex(ctx context.Context, tenantID, registryID, repository, tag string, ix StoredIndex) error
	// VerifyIndex records that ghcr.io confirmed the stored index with
	// digest at at.
	VerifyIndex(ctx context.Context, registryID, repository, tag, digest string, at time.Time) error
}

// Served is what the request path reads and writes: the map, and the stored
// indexes.
type Served interface {
	Lookup
	Indexes
	MetadataRequests
	PutBottles(ctx context.Context, rows []BottleRow) (PutResult, error)
}

// MetadataRequests remembers which platform-tagged metadata files clients
// ask for, deployment-wide, so each replica can fetch them before it is
// asked.
type MetadataRequests interface {
	// NoteMetadataRequest records that file was asked for at at.
	NoteMetadataRequest(ctx context.Context, file string, at time.Time) error
	// RequestedMetadata are the files asked for since since, most recent
	// first, at most limit.
	RequestedMetadata(ctx context.Context, since time.Time, limit int) ([]string, error)
}

// Store is the deployment-wide digest map and what keeps it.
type Store interface {
	Lookup
	Indexes
	// PutBottles adds rows to the map. A digest it already holds keeps its
	// identity: a row that agrees may fill a missing licence or
	// version_scheme, and one that disagrees is recorded as a conflict and
	// otherwise ignored.
	PutBottles(ctx context.Context, rows []BottleRow) (PutResult, error)
	// PutFormulae records each formula's repository and current tag.
	PutFormulae(ctx context.Context, formulae []Formula) error
	// PublishGeneration records g as file's current generation.
	PublishGeneration(ctx context.Context, file string, g Generation) error
	// SweepIndexBodies removes stored index bodies no registry's tag names
	// that were stored before cutoff, and returns how many it removed.
	SweepIndexBodies(ctx context.Context, cutoff time.Time) (int64, error)
	// ConflictCount is how many conflicts are recorded.
	ConflictCount(ctx context.Context) (int64, error)
	// InUse reports whether any tenant has a homebrew registry that has not
	// been removed.
	InUse(ctx context.Context) (bool, error)
}
