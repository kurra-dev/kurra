// Package transfer names how a response body sent to a client ended, on two
// axes with small, fixed label sets so they can label metrics: what ended it
// (Terminator) and how far it had got (Phase).
package transfer

import "errors"

// Terminator is what ended a transfer.
type Terminator string

const (
	// None: the body was sent whole.
	None Terminator = "none"
	// Client: the client went away or its connection failed.
	Client Terminator = "client"
	// ClientTimeout: the client stopped reading for the write idle timeout.
	ClientTimeout Terminator = "client_timeout"
	// Upstream: the upstream registry failed or ended the body early.
	Upstream Terminator = "upstream"
	// UpstreamTimeout: the upstream stopped sending.
	UpstreamTimeout Terminator = "upstream_timeout"
	// Storage: the object store failed or ended the body early.
	Storage Terminator = "storage"
	// StorageTimeout: the object store stopped sending.
	StorageTimeout Terminator = "storage_timeout"
	// Policy: a governance check refused the artifact.
	Policy Terminator = "policy"
	// Integrity: the bytes did not match their checksum.
	Integrity Terminator = "integrity"
	// Limit: one of kurra's own limits, such as a size cap or a rate limit.
	Limit Terminator = "limit"
	// Shutdown: kurra closed the connection while stopping.
	Shutdown Terminator = "shutdown"
)

var terminators = map[Terminator]struct{}{
	None: {}, Client: {}, ClientTimeout: {}, Upstream: {}, UpstreamTimeout: {},
	Storage: {}, StorageTimeout: {}, Policy: {}, Integrity: {}, Limit: {}, Shutdown: {},
}

// ParseTerminator returns the terminator named s; ok is false, and the
// terminator empty, for any other string.
func ParseTerminator(s string) (Terminator, bool) {
	t := Terminator(s)
	if _, ok := terminators[t]; !ok {
		return "", false
	}
	return t, true
}

// Timeout is the timeout form of a source terminator: Storage becomes
// StorageTimeout, Upstream UpstreamTimeout, Client ClientTimeout. Any other
// terminator is returned as it is.
func (t Terminator) Timeout() Terminator {
	switch t {
	case Storage:
		return StorageTimeout
	case Upstream:
		return UpstreamTimeout
	case Client:
		return ClientTimeout
	}
	return t
}

// Phase is how far a transfer had got when it ended.
type Phase string

const (
	// Open: before the first body byte (storage or upstream headers, gates).
	Open Phase = "open"
	// Data: part way through the body.
	Data Phase = "data"
	// Last: at the end of the body. A whole transfer ends here, and so does
	// one refused by a check that runs once every byte has been read.
	Last Phase = "last"
)

// Terminating is an error that says which terminator it stands for. An error
// anywhere in a chain that implements it decides the terminator before any
// other rule.
type Terminating interface {
	TransferTerminator() string
}

// TerminatorOf returns the terminator the first Terminating error in err's
// chain names. ok is false when there is none or it names no known
// terminator.
func TerminatorOf(err error) (Terminator, bool) {
	var t Terminating
	if !errors.As(err, &t) {
		return "", false
	}
	return ParseTerminator(t.TransferTerminator())
}
