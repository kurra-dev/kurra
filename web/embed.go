// Package web embeds the built frontend (web/dist, produced by `make
// frontend-build`) into the kurra binary — see
// the frontend plan §5. internal/api/spa.go
// serves this at /dashboard/*, gated behind KURRA_WEB_UI_ENABLED.
//
// The embed directive below can't reach outside the directory containing
// this file, which is why this tiny shim package exists at the repo root
// next to web/dist rather than living in internal/api directly.
//
// dist/index.html is checked into git as a placeholder specifically so
// this compiles on a fresh clone before `make frontend-build` has ever
// run — see web/.gitignore's comment.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
