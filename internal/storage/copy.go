package storage

import (
	"context"
	"errors"
	"fmt"
)

// StagingDir is the directory, under a registry's or tenant's prefix, where a
// fetch holds an object while its checks run. Nothing serves from it.
const StagingDir = ".pending"

// ErrCopyUnsupported is returned by Copier.Copy for an object the backend
// cannot copy server side (for example one over its single-copy size limit);
// the caller copies by reading and writing instead.
var ErrCopyUnsupported = errors.New("storage: server-side copy unsupported for this object")

// Copier is an optional Store extension (feature-detected like Stater) that
// copies an object inside the store without moving its bytes through the caller.
type Copier interface {
	// Copy makes dst a copy of src. It returns ErrNotFound if src is absent.
	Copy(ctx context.Context, src, dst string) error
}

// Unwrapper is implemented by a Store that wraps another, so optional
// extensions the wrapper does not forward can still be found.
type Unwrapper interface {
	Unwrap() Store
}

// copierOf returns the first Copier in s's chain of wrapped stores.
func copierOf(s Store) (Copier, bool) {
	for s != nil {
		if c, ok := s.(Copier); ok {
			return c, true
		}
		u, ok := s.(Unwrapper)
		if !ok {
			return nil, false
		}
		s = u.Unwrap()
	}
	return nil, false
}

// Promote makes dst hold what src holds and then removes src. It is how an
// object written under a name nobody reads is published under its real one:
// dst appears whole, only when the caller decides it should. The backend
// copies server side where it can, and otherwise the object is read from src
// and written to dst.
//
// Removing src is best effort: dst is already in place and src is a name
// nothing serves from.
func Promote(ctx context.Context, s Store, src, dst string) error {
	if c, ok := copierOf(s); ok {
		err := c.Copy(ctx, src, dst)
		if err == nil {
			_ = s.Delete(ctx, src)
			return nil
		}
		if !errors.Is(err, ErrCopyUnsupported) {
			return fmt.Errorf("storage: promote %s: %w", src, err)
		}
	}
	rc, err := s.Get(ctx, src)
	if err != nil {
		return fmt.Errorf("storage: promote %s: %w", src, err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := s.Put(ctx, dst, rc); err != nil {
		_ = s.Delete(ctx, dst)
		return fmt.Errorf("storage: promote %s: %w", src, err)
	}
	_ = s.Delete(ctx, src)
	return nil
}
