// Command kurra runs the open-source kurra server. See the architecture doc.
package main

import "github.com/kurra-dev/kurra/internal/app"

// version is the release version, stamped at build time with
// -ldflags "-X main.version=<version>"; "dev" for an unstamped build.
var version = "dev"

func main() {
	app.Run(version, app.OSS())
}
