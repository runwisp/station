// Package healthhandlers exposes a single GET /healthz operation.
package healthhandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
)

// Output is the JSON response for /healthz. No version: this listener is
// public, and an exact release tells a scanner which advisories apply. The
// ops listener's /healthz, GET /api/v1/me and `station --version` report it.
type Output struct {
	Body struct {
		Status string `json:"status" example:"ok"`
	}
}

// Register mounts GET /healthz.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "healthz",
		Method:      http.MethodGet,
		Path:        "/healthz",
		Summary:     "Liveness probe",
		Tags:        []string{"meta"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, _ *struct{}) (*Output, error) {
		out := &Output{}
		out.Body.Status = "ok"
		return out, nil
	})
}
