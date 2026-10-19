package middleware

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// A list route marked MetaScopedList lets a caller with only scoped task
// grants through, narrowed to them; an unmarked one still refuses them.
func TestScopedListRoute(t *testing.T) {
	for _, c := range []struct {
		name   string
		perms  []string
		scoped bool
		status int
		scope  *domain.TaskScope
	}{
		{"global grant: unrestricted", []string{"tasks.read"}, true, 200, nil},
		{"scoped grant on scoped list", []string{"tasks.[t1].read"}, true, 200, &domain.TaskScope{TaskIDs: []string{"t1"}}},
		{"scoped grant on plain route", []string{"tasks.[t1].read"}, false, 403, nil},
		{"no grant", []string{"runners.read"}, true, 403, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, api := humatest.New(t)
			sess := core.Session{UserID: "u", Permissions: c.perms}
			api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
				next(huma.WithContext(ctx, WithSession(ctx.Context(), sess)))
			})
			api.UseMiddleware(Permissions(api, nil, nil, nil))
			var got *domain.TaskScope
			huma.Register(api, huma.Operation{
				OperationID: "list", Method: http.MethodGet, Path: "/list",
				Metadata: map[string]any{MetaPermissions: []string{"tasks.read"}, MetaScopedList: c.scoped},
			}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
				got = TaskScopeFrom(ctx)
				return nil, nil
			})
			resp := api.Get("/list")
			if resp.Code/100 != c.status/100 {
				t.Fatalf("status = %d, want %d", resp.Code, c.status)
			}
			if (got == nil) != (c.scope == nil) || (got != nil && got.TaskIDs[0] != c.scope.TaskIDs[0]) {
				t.Fatalf("scope = %+v, want %+v", got, c.scope)
			}
		})
	}
}
