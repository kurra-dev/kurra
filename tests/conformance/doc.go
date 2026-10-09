// Package conformance is the ecosystem conformance suite: real package
// manager clients in ephemeral containers, an isolated network whose only
// reachable service is kurra, and assertions on both client behaviour and
// request traces. The runnable pieces are cmd/conformance and the Docker-
// gated tests in this package; see README.md.
package conformance
