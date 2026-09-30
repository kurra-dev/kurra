##@ Web-new (Go serving)

# The app build (web-new/dist-app) is what web-new/embed.go go:embeds. Not a
# dependency of `make build`: the checked-in dist-app/index.html placeholder
# keeps a fresh clone compiling. Needs web-new's `build:app` npm script.
.PHONY: frontend-new-build
frontend-new-build: webnew-install ## Build the new console into web-new/dist-app (what `make build` go:embeds, served at /dashboard-new/)
	cd web-new && npm run build:app

.PHONY: build-with-frontends
build-with-frontends: frontend-build frontend-new-build build ## Build both consoles, then the kurra binary embedding them
