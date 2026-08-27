// Command cachegate runs the cachegate API server: a caching pull-through
// proxy for package registries with integrated security scanning,
// compliance policy enforcement, and audit logging.
package main

import (
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/therealgambo/cachegate/internal/api"
	"github.com/therealgambo/cachegate/internal/config"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/registry/npm"
)

func main() {
	cfg := config.Load()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	reg := registry.NewManager()
	reg.Register(npm.New())

	router := api.NewRouter(api.Deps{Registry: reg})

	slog.Info("starting cachegate", "addr", cfg.Addr, "env", cfg.Environment)
	if err := http.ListenAndServe(cfg.Addr, router); err != nil {
		log.Fatal(err)
	}
}
