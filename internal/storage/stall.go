package storage

// ErrReadStalled is returned when a read of a stored object waited too long
// for storage to send more of it.
var ErrReadStalled error = &stall{"storage: read stalled"}

// ErrWriteStalled is returned when a write stopped making progress: storage
// took too long to accept the bytes it was given, or to finish with them.
var ErrWriteStalled error = &stall{"storage: write stalled"}

type stall struct{ msg string }

func (e *stall) Error() string { return e.msg }

// TransferTerminator names the leg a failed transfer is blamed on.
func (*stall) TransferTerminator() string { return "storage_timeout" }
