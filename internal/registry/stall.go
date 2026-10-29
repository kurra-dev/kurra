package registry

// ErrUpstreamStalled is returned when an upstream stopped sending partway
// through a body, or sent it too slowly or for too long to be worth waiting
// for.
var ErrUpstreamStalled error = &upstreamStall{}

type upstreamStall struct{}

func (*upstreamStall) Error() string { return "cache: upstream stopped sending" }

// TransferTerminator names the leg a failed transfer is blamed on.
func (*upstreamStall) TransferTerminator() string { return "upstream_timeout" }
