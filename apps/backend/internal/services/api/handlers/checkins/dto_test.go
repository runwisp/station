package checkinshandlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// The dashboard repeats the parameter (name=a&name=b), which huma reads only
// with ",explode"; without it, all but the first name are dropped.
func TestListTakesSeveralNames(t *testing.T) {
	mux := http.NewServeMux()
	var got []string
	huma.Get(humago.New(mux, huma.DefaultConfig("t", "1")), "/{orgId}", func(_ context.Context, in *ListInput) (*struct{}, error) {
		got = in.Names
		return nil, nil
	})
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/acme?name=a&name=b", nil))
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("names = %q", got)
	}
}
