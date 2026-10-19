package runnertoken

import (
	"errors"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestMintRoundTrip(t *testing.T) {
	tok, hash, hint, err := Mint("org-abc", "runner-xyz")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if !strings.HasPrefix(tok, domain.RunnerTokenPrefix) {
		t.Fatalf("token missing prefix: %q", tok)
	}
	if len(hash) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hash))
	}
	if !strings.HasPrefix(hint, "...") || len(hint) != 9 {
		t.Fatalf("hint = %q, want ...xxxxxx", hint)
	}
	if !strings.HasSuffix(tok, hint[3:]) {
		t.Fatalf("hint %q does not match tail of token %q", hint, tok)
	}

	gotOrg, gotRunner, err := Decode(tok)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if gotOrg != "org-abc" || gotRunner != "runner-xyz" {
		t.Fatalf("decoded (%q,%q), want (org-abc, runner-xyz)", gotOrg, gotRunner)
	}
}

func TestHashIsDeterministic(t *testing.T) {
	a, b := Hash("rwrun_abc"), Hash("rwrun_abc")
	if a != b {
		t.Fatal("hash not deterministic")
	}
	if a == Hash("rwrun_xyz") {
		t.Fatal("hash collides for different inputs")
	}
}

func TestDecodeBadPrefix(t *testing.T) {
	_, _, err := Decode("bad_token")
	var e *Error
	if !errors.As(err, &e) || e.Code != ErrCodeInvalidTokenFormat {
		t.Fatalf("err = %v, want invalid_token_format", err)
	}
}

func TestDecodeRejectsOversizeToken(t *testing.T) {
	_, _, err := Decode(domain.RunnerTokenPrefix + strings.Repeat("z", MaxTokenBytes))
	var e *Error
	if !errors.As(err, &e) || e.Code != ErrCodeInvalidTokenFormat {
		t.Fatalf("err = %v, want invalid_token_format", err)
	}
}

func TestDecodeTamperedBody(t *testing.T) {
	_, _, err := Decode(domain.RunnerTokenPrefix + "!!!")
	if err == nil {
		t.Fatal("expected decode error")
	}
	var e *Error
	if !errors.As(err, &e) || e.Code != ErrCodeInvalidToken {
		t.Fatalf("err = %v, want invalid_token", err)
	}
}

func TestFromAuthorization(t *testing.T) {
	cases := []struct {
		header string
		want   string
		err    bool
	}{
		{"", "", true},
		{"Bearer", "", true},
		{"Bearer ", "", true},
		{"Bearer rwrun_abc", "rwrun_abc", false},
		{"bearer rwrun_abc", "rwrun_abc", false},
		{"Token rwrun_abc", "", true},
		{"Bearer " + strings.Repeat("z", MaxTokenBytes+1), "", true},
	}
	for _, c := range cases {
		got, err := FromAuthorization(c.header)
		if (err != nil) != c.err {
			t.Errorf("header %q: err = %v, want err=%v", c.header, err, c.err)
		}
		if got != c.want {
			t.Errorf("header %q: got %q, want %q", c.header, got, c.want)
		}
	}
}
