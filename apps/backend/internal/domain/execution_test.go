package domain

import (
	"strings"
	"testing"
)

func TestTriggerEncodeDecodeRoundTrip(t *testing.T) {
	cases := []TriggerType{
		TriggerManual,
		TriggerSchedule,
		TriggerSuccess,
		TriggerFailure,
	}
	for _, tt := range cases {
		t.Run(string(tt), func(t *testing.T) {
			if got := tt.Encode().Decode(); got != tt {
				t.Fatalf("round-trip: %q.Encode().Decode() = %q, want %q", tt, got, tt)
			}
		})
	}
}

func TestTriggerCodeUnknownDefaultsToManual(t *testing.T) {
	if got := TriggerCode("?").Decode(); got != TriggerManual {
		t.Fatalf("unknown code should decode to manual, got %q", got)
	}
	if got := TriggerType("nope").Encode(); got != TriggerCodeManual {
		t.Fatalf("unknown name should encode to manual code, got %q", got)
	}
}

func TestValidExecutionID(t *testing.T) {
	for _, id := range []string{"01JH8Z6Q4V3N2M1K0P9R8S7T6W", "exe-1", "run_2"} {
		if !ValidExecutionID(id) {
			t.Errorf("%q rejected", id)
		}
	}
	for _, id := range []string{"", ".", "..", "../../other/2026-05", "a/b", "a b", strings.Repeat("a", 65)} {
		if ValidExecutionID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}
