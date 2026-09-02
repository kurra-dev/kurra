// Package openapi embeds the generated OpenAPI spec and a vendored Redoc
// viewer, served at /docs by internal/api/router.go.
//
// swagger.json/swagger.yaml are produced by `make openapi-gen` (see
// make/Makefile.enterprise.mk) — everything in this file is hand-written
// and never touched by that command. Earlier this package held a
// swag-generated docs.go that registered the spec into swaggo/swag's
// runtime registry; that pulled go-openapi + mailru/easyjson +
// josharian/intern into the binary just to back a map lookup. Serving the
// static JSON directly needs none of that.
//
// redoc.standalone.js is vendored (not CDN-loaded) so /docs works in an
// air-gapped deployment — same reasoning as web/embed.go vendoring the
// console's own JS bundle. See redoc.standalone.js.LICENSE.txt for
// third-party license notices bundled inside it.
package openapi

import _ "embed"

//go:embed swagger.json
var SwaggerJSON []byte

//go:embed redoc.standalone.js
var RedocJS []byte

//go:embed index.html
var IndexHTML []byte
