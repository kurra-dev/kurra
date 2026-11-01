package cache

import (
	"errors"
)

// ErrStorage matches a failure of the tenant's storage itself (an existence
// check, a read or a write), as opposed to a failure of the upstream.
var ErrStorage = errors.New("cache: storage failed")

// ErrStorageWrite matches the ErrStorage of a write that failed: nothing was
// stored, and a retry may succeed.
var ErrStorageWrite = errors.New("cache: storage write failed")

// storageError is a storage failure during op ("check", "read", "write").
type storageError struct {
	op  string
	err error
}

// storageFailure wraps err, a failure of storage during op, so it matches
// ErrStorage.
func storageFailure(op string, err error) error {
	return &storageError{op: op, err: err}
}

func (e *storageError) Error() string { return "cache: " + e.op + " storage: " + e.err.Error() }

func (e *storageError) Unwrap() error { return e.err }

func (e *storageError) Is(target error) bool {
	return target == ErrStorage || (target == ErrStorageWrite && e.op == "write")
}

// TransferTerminator names storage as the leg a failed transfer is blamed on,
// or the leg the wrapped error names (a storage timeout, or the upstream
// whose body a write was reading from).
func (e *storageError) TransferTerminator() string {
	var named interface{ TransferTerminator() string }
	if errors.As(e.err, &named) {
		return named.TransferTerminator()
	}
	return "storage"
}
