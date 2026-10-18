package domain

import "testing"

func TestEventDetail(t *testing.T) {
	if got := EventDetail("status", "ok", "endReason", ""); got != `{"status":"ok"}` {
		t.Errorf("EventDetail dropped/kept wrong pairs: %q", got)
	}
	if got := EventDetail("a", "", "b", ""); got != "" {
		t.Errorf("all-empty EventDetail = %q want \"\"", got)
	}
	if got := EventDetail("only"); got != "" {
		t.Errorf("odd-arity EventDetail = %q want \"\"", got)
	}
}
