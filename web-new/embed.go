// Package webnew embeds the built new frontend (web-new/dist-app, produced
// by `make frontend-new-build`) into the kurra binary. internal/api/spa.go
// serves this at /dashboard-new/*, gated behind KURRA_WEB_NEW_UI_ENABLED.
//
// The embed directive below can't reach outside the directory containing
// this file, which is why this tiny shim package exists next to
// web-new/dist-app rather than living in internal/api directly.
//
// dist-app/index.html is checked into git as a placeholder specifically so
// this compiles on a fresh clone before the app has ever been built — see
// web-new/.gitignore.
package webnew

import "embed"

//go:embed all:dist-app
var Dist embed.FS
