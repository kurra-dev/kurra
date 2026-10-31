package storage

import (
	"context"
	"time"
)

// IncompleteUpload is a write that was started and neither finished nor
// abandoned, such as an S3 multipart upload left by a process that died
// midway. It is never readable at its key, but its parts are stored.
type IncompleteUpload struct {
	Key       string
	UploadID  string
	Initiated time.Time
}

// UploadPage is one page of ListIncompleteUploads results. NextCursor is empty
// on the last page.
type UploadPage struct {
	Uploads    []IncompleteUpload
	NextCursor string
}

// UploadSweeper is an optional Store extension (found with UploadSweeperOf)
// for a backend whose writes can be left open, so the parts of an upload a
// crash abandoned can be removed. A backend with no such notion has nothing to
// sweep.
type UploadSweeper interface {
	// ListIncompleteUploads returns the open uploads under prefix that were
	// started before olderThan, starting after cursor ("" for the first page).
	// Only keys under prefix are returned, and an empty prefix is
	// ErrEmptyPrefix. A page may be empty while NextCursor is not.
	ListIncompleteUploads(ctx context.Context, prefix, cursor string, olderThan time.Time) (UploadPage, error)

	// AbortUpload abandons the upload and removes its parts. Aborting an
	// upload that is already gone is not an error.
	AbortUpload(ctx context.Context, key, uploadID string) error
}

// UploadSweeperOf returns the first UploadSweeper in s's chain of wrapped
// stores.
func UploadSweeperOf(s Store) (UploadSweeper, bool) {
	for s != nil {
		if u, ok := s.(UploadSweeper); ok {
			return u, true
		}
		w, ok := s.(Unwrapper)
		if !ok {
			return nil, false
		}
		s = w.Unwrap()
	}
	return nil, false
}
