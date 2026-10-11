// Package web embeds the built web console (web/dist-app, produced
// by `make webnew-app-build`, which `make build` runs first) into the kurra
// binary. internal/api/spa.go serves this at /dashboard/*, always on.
//
// The embed directive below can't reach outside the directory containing
// this file, which is why this tiny shim package exists next to
// web/dist-app rather than living in internal/api directly.
//
// dist-app/index.html is checked into git as a placeholder specifically so
// this compiles on a fresh clone before the app has ever been built — see
// web/.gitignore.
package web

import "embed"

//go:embed all:dist-app
var Dist embed.FS
