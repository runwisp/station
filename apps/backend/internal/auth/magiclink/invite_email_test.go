package magiclink

import (
	"strings"
	"testing"
	"time"
)

func TestFormatExpiry(t *testing.T) {
	at := time.Date(2026, 10, 20, 13, 6, 0, 0, time.UTC)
	for _, c := range []struct{ zone, want string }{
		{"UTC", "Tue 20 Oct 13:06 UTC"},
		{"Europe/Bratislava", "Tue 20 Oct 15:06 UTC+2"},
		{"America/St_Johns", "Tue 20 Oct 10:36 UTC-2:30"},
		{"Asia/Kolkata", "Tue 20 Oct 18:36 UTC+5:30"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		if got := formatExpiry(at, loc); got != c.want {
			t.Errorf("%s: got %q, want %q", c.zone, got, c.want)
		}
	}
}

func TestInviteHTMLEscapes(t *testing.T) {
	html, err := inviteEmail{OrgName: "<b>Acme</b>", Email: "a@x.com", Link: "https://d/invite/t", Expires: "x"}.html()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<b>Acme</b>") || !strings.Contains(html, `href="https://d/invite/t"`) {
		t.Fatalf("org name not escaped or link missing:\n%s", html)
	}
}
