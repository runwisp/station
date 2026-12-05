package apikey

import (
	"strings"
	"testing"
)

func TestFromAuthorization(t *testing.T) {
	cases := map[string]string{
		"":                   "",
		"Bearer":             "",
		"Bearer ":            "",
		"Bearer rwapi_abc":   "rwapi_abc",
		"bearer  rwapi_abc ": "rwapi_abc",
		"Token rwapi_abc":    "",
		"Bearer rwrun_abc":   "",
		"Bearer rwapi_" + strings.Repeat("z", maxTokenBytes): "",
	}
	for header, want := range cases {
		got, ok := FromAuthorization(header)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q, %v; want %q", header, got, ok, want)
		}
	}
}
