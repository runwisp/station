// Command gen-openapi serializes the api module's OpenAPI 3.1 spec to
// apps/backend/api/openapi.yaml. Operation handler bodies do not run during
// serialization, so passing zero-value Deps is safe.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

func main() {
	out := flagOrDefault()

	mux := chi.NewRouter()
	humaCfg := huma.DefaultConfig("RunWisp Station API", router.APIVersion)
	humaCfg.OpenAPI.Info.Description = "Control-plane HTTP API for RunWisp Station."
	api := humachi.New(mux, humaCfg)

	router.RegisterRoutes(api, router.Deps{}, config.APIConfig{})

	yaml, err := api.OpenAPI().YAML()
	if err != nil {
		fail("serialize openapi: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fail("mkdir: %v", err)
	}
	if err := os.WriteFile(out, yaml, 0o644); err != nil {
		fail("write %s: %v", out, err)
	}
	fmt.Printf("wrote %s (%d bytes)\n", out, len(yaml))
}

func flagOrDefault() string {
	if len(os.Args) > 1 {
		return os.Args[1]
	}
	return "api/openapi.yaml"
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
