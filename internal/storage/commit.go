package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// MaxParts is the most parts one PendingObject takes, S3's multipart limit.
const MaxParts = 10000

// ErrPendingDone is returned by a PendingObject that has already been
// committed or aborted.
var ErrPendingDone = errors.New("storage: pending object already committed or aborted")

// ErrInvalidPart is returned for a part outside the rules PendingObject
// states: a number out of range, a size over PartSize or unlike r's length,
// or, at Commit, a missing or short part.
var ErrInvalidPart = errors.New("storage: invalid part")

// Committer is an optional Store extension (found with CommitterOf) for a
// write that appears under its key only when the caller commits it, so bytes
// still being judged are never readable.
type Committer interface {
	// Begin starts a write of key. size is the object's length when known,
	// else -1; it only sizes the parts.
	Begin(ctx context.Context, key string, size int64) (PendingObject, error)
}

// PendingObject is a write in progress. Nothing is readable at its key until
// Commit returns; Abort discards what was sent.
type PendingObject interface {
	// PartSize is the length of every part but the last.
	PartSize() int64
	// Part stores part n, from 1 to MaxParts. r holds exactly size bytes, at
	// most PartSize; it is read again from its start on a retry and must stay
	// readable until Commit or Abort returns, because a first part may be
	// sent only at Commit. Parts may be sent concurrently and in any order,
	// and sending part n again replaces it.
	Part(ctx context.Context, n int, r io.ReadSeeker, size int64) error
	// Commit publishes parts 1 to parts as the object, atomically, and
	// returns its size and ETag (no LastModified). Parts above that number
	// are discarded. Call it once every Part has returned. A failed Commit
	// leaves the object unpublished, for Abort or another Commit.
	Commit(ctx context.Context, parts int) (ObjectInfo, error)
	// Abort discards every part and stops the Parts in flight. It is safe to
	// call more than once, and after Commit it does nothing.
	Abort(ctx context.Context) error
}

// ConditionalCommitter is a Committer that may have nothing to commit with,
// such as a wrapper over a store that is not a Committer.
type ConditionalCommitter interface {
	Committer
	CanCommit() bool
}

// CommitterOf returns the first Committer in s's chain of wrapped stores that
// can commit.
func CommitterOf(s Store) (Committer, bool) {
	for s != nil {
		if c, ok := s.(Committer); ok {
			if cc, ok := c.(ConditionalCommitter); !ok || cc.CanCommit() {
				return c, true
			}
		}
		u, ok := s.(Unwrapper)
		if !ok {
			return nil, false
		}
		s = u.Unwrap()
	}
	return nil, false
}

// PartSizeFor is the part size for an object of size bytes (-1 when unknown):
// base, raised so the object fits in MaxParts.
func PartSizeFor(size, base int64) int64 {
	if need := (size + MaxParts - 1) / MaxParts; need > base {
		return need
	}
	return base
}

// CheckPart applies PendingObject.Part's rules to part n of size bytes in r,
// leaving r at its start.
func CheckPart(n int, r io.Seeker, size, partSize int64) error {
	if n < 1 || n > MaxParts {
		return fmt.Errorf("%w: part %d is outside 1 to %d", ErrInvalidPart, n, MaxParts)
	}
	if size < 0 || size > partSize {
		return fmt.Errorf("%w: part %d has %d bytes, outside 0 to the part size %d", ErrInvalidPart, n, size, partSize)
	}
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if end != size {
		return fmt.Errorf("%w: part %d says %d bytes but holds %d", ErrInvalidPart, n, size, end)
	}
	return nil
}

// CheckParts applies PendingObject.Commit's rules to parts 1 to parts, whose
// sizes are in sizes, and returns the object's size.
func CheckParts(sizes map[int]int64, parts int, partSize int64) (int64, error) {
	if parts < 0 || parts > MaxParts {
		return 0, fmt.Errorf("%w: %d parts is outside 0 to %d", ErrInvalidPart, parts, MaxParts)
	}
	var total int64
	for n := 1; n <= parts; n++ {
		size, ok := sizes[n]
		switch {
		case !ok:
			return 0, fmt.Errorf("%w: part %d of %d was not sent", ErrInvalidPart, n, parts)
		case n < parts && size != partSize:
			return 0, fmt.Errorf("%w: part %d of %d has %d bytes, not the part size %d", ErrInvalidPart, n, parts, size, partSize)
		}
		total += size
	}
	return total, nil
}
