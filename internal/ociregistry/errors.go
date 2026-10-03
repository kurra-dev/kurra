package ociregistry

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes from the OCI Distribution Spec's error table.
const (
	CodeBlobUnknown         = "BLOB_UNKNOWN"
	CodeBlobUploadInvalid   = "BLOB_UPLOAD_INVALID"
	CodeBlobUploadUnknown   = "BLOB_UPLOAD_UNKNOWN"
	CodeDigestInvalid       = "DIGEST_INVALID"
	CodeManifestBlobUnknown = "MANIFEST_BLOB_UNKNOWN"
	CodeManifestInvalid     = "MANIFEST_INVALID"
	CodeManifestUnknown     = "MANIFEST_UNKNOWN"
	CodeNameInvalid         = "NAME_INVALID"
	CodeNameUnknown         = "NAME_UNKNOWN"
	CodeSizeInvalid         = "SIZE_INVALID"
	CodeTagInvalid          = "TAG_INVALID"
	CodeUnsupported         = "UNSUPPORTED"
	CodePaginationInvalid   = "PAGINATION_NUMBER_INVALID"
	CodeRangeInvalid        = "RANGE_INVALID"
	CodeDenied              = "DENIED"
	CodeTooManyRequests     = "TOOMANYREQUESTS"
)

// Error is a registry error: an HTTP status plus the spec's error code.
type Error struct {
	Status  int
	Code    string
	Message string
	Detail  any

	// Offset is the committed size of an upload whose chunk was refused;
	// HasOffset says it is set.
	Offset    int64
	HasOffset bool
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func newError(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError returns err as an *Error when it is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

func errNameInvalid(name string) *Error {
	return newError(http.StatusBadRequest, CodeNameInvalid, "invalid repository name %q", name)
}

func errNameUnknown(name string) *Error {
	return newError(http.StatusNotFound, CodeNameUnknown, "repository %q is unknown", name)
}

func errDigestInvalid(format string, args ...any) *Error {
	return newError(http.StatusBadRequest, CodeDigestInvalid, format, args...)
}

func errBlobUnknown(digest string) *Error {
	e := newError(http.StatusNotFound, CodeBlobUnknown, "blob unknown to registry")
	e.Detail = map[string]string{"digest": digest}
	return e
}

func errBlobReferenced(digest, manifest string) *Error {
	e := newError(http.StatusConflict, CodeDenied, "the blob is used by a manifest of this repository: delete the manifest first")
	e.Detail = map[string]string{"digest": digest, "manifest": manifest}
	return e
}

func errManifestRemoved(digest string) *Error {
	e := newError(http.StatusConflict, CodeDenied, "the manifest was removed from this repository and cannot be pushed again until it is restored")
	e.Detail = map[string]string{"digest": digest}
	return e
}

func errManifestUnknown(ref string) *Error {
	e := newError(http.StatusNotFound, CodeManifestUnknown, "manifest unknown")
	e.Detail = map[string]string{"reference": ref}
	return e
}

func errUploadUnknown(id string) *Error {
	e := newError(http.StatusNotFound, CodeBlobUploadUnknown, "blob upload unknown to registry")
	e.Detail = map[string]string{"session": id}
	return e
}

func errManifestInvalid(format string, args ...any) *Error {
	return newError(http.StatusBadRequest, CodeManifestInvalid, format, args...)
}

func errManifestBlobUnknown(digest, why string) *Error {
	e := newError(http.StatusBadRequest, CodeManifestBlobUnknown, "%s", why)
	e.Detail = map[string]string{"digest": digest}
	return e
}

func errTooLarge(what string, limit int64) *Error {
	return newError(http.StatusRequestEntityTooLarge, CodeSizeInvalid, "%s exceeds the %d byte limit", what, limit)
}

// errRange is an upload chunk the registry cannot append: offset is the
// upload's current committed size, which the client resumes from.
func errRange(offset int64, format string, args ...any) *Error {
	e := newError(http.StatusRequestedRangeNotSatisfiable, CodeRangeInvalid, format, args...)
	e.Offset = offset
	e.HasOffset = true
	return e
}
