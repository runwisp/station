package logquery

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		q     string
		cs    bool
		terms []Term
		keys  []Keys
	}{
		{q: "*Exception", terms: []Term{{Parts: []string{"exception"}}},
			keys: []Keys{{Trigrams: []string{"exc", "xce", "cep", "ept", "pti", "tio", "ion"}}}},
		{q: "ErrorException", cs: true, terms: []Term{{Parts: []string{"ErrorException"}, WordStart: true, WordEnd: true}},
			keys: []Keys{{Words: []string{"errorexception"}}}},
		{q: "status*error", terms: []Term{{Parts: []string{"status", "error"}, WordStart: true}},
			keys: []Keys{{Trigrams: []string{"sta", "tat", "atu", "tus", "err", "rro", "ror"}}}},
		{q: `"connection refused" db`, terms: []Term{
			{Parts: []string{"connection refused"}, WordStart: true, WordEnd: true},
			{Parts: []string{"db"}, WordStart: true, WordEnd: true},
		}, keys: []Keys{{Words: []string{"connection", "refused"}}, {}}},
		{q: "550e8400-e29b-41d4-a716-446655440000", terms: []Term{{Parts: []string{"550e8400-e29b-41d4-a716-446655440000"}, WordStart: true, WordEnd: true}},
			keys: []Keys{{Words: []string{"550e8400", "e29b", "41d4", "a716", "446655440000"}}}},
		{q: "a1b2c3d*", terms: []Term{{Parts: []string{"a1b2c3d"}, WordStart: true}},
			keys: []Keys{{Trigrams: []string{"a1b", "1b2", "b2c", "2c3", "c3d"}}}},
		{q: "-foo", terms: []Term{{Parts: []string{"-foo"}, WordEnd: true}}, keys: []Keys{{Words: []string{"foo"}}}},
		{q: `*foo bar* "*x baz qux*"`, terms: []Term{
			{Parts: []string{"foo"}},
			{Parts: []string{"bar"}, WordStart: true},
			{Parts: []string{"x baz qux"}},
		}, keys: []Keys{
			{Trigrams: []string{"foo"}},
			{Trigrams: []string{"bar"}},
			{Words: []string{"baz"}, Trigrams: []string{"qux"}},
		}},
		{q: `a\*b\"c\\d\e abc`, terms: []Term{
			{Parts: []string{`a*b"c\d\e`}, WordStart: true, WordEnd: true},
			{Parts: []string{"abc"}, WordStart: true, WordEnd: true},
		}, keys: []Keys{{}, {Words: []string{"abc"}}}},
		{q: "foo**bar  *  \"\"", terms: []Term{{Parts: []string{"foo", "bar"}, WordStart: true}},
			keys: []Keys{{Trigrams: []string{"foo", "bar"}}}},
		{q: "ÜBERGRÖSSE", terms: []Term{{Parts: []string{"übergrösse"}, WordStart: true, WordEnd: true}},
			keys: []Keys{{Words: []string{"übergrösse"}}}},
		{q: "日本語", terms: []Term{{Parts: []string{"日本語"}, WordStart: true, WordEnd: true}},
			keys: []Keys{{Words: []string{"日本語"}}}},
	}
	for _, tc := range tests {
		q, err := Parse(tc.q, tc.cs)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.q, err)
			continue
		}
		if !reflect.DeepEqual(q.Terms(), tc.terms) {
			t.Errorf("Parse(%q) terms = %+v, want %+v", tc.q, q.Terms(), tc.terms)
		}
		if !reflect.DeepEqual(q.Keys(), tc.keys) {
			t.Errorf("Parse(%q) keys = %+v, want %+v", tc.q, q.Keys(), tc.keys)
		}
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		q    string
		want error
	}{
		{"", ErrNoWord},
		{"ab cd*ef", ErrNoWord},
		{"*", ErrNoWord},
		{"a-b-c", ErrNoWord},
		{`"unterminated`, ErrUnterminatedQuote},
		{"one two three four five six seven eight nine", ErrTooManyTerms},
		{strings.Repeat("x", 257), ErrTooLong},
	}
	for _, tc := range tests {
		_, err := Parse(tc.q, false)
		if !errors.Is(err, tc.want) {
			t.Errorf("Parse(%q) = %v, want %v", tc.q, err, tc.want)
		}
		var pe ParseError
		if !errors.As(err, &pe) {
			t.Errorf("Parse(%q) error %T is not a ParseError", tc.q, err)
		}
	}
	if _, err := Parse("one two three four five six seven eight", false); err != nil {
		t.Errorf("8 terms: %v", err)
	}
	if _, err := Parse(strings.Repeat("x", 256), false); err != nil {
		t.Errorf("256 bytes: %v", err)
	}
}

func TestMatch(t *testing.T) {
	tests := []struct {
		q    string
		cs   bool
		line string
		want bool
	}{
		{q: "*Exception", line: "java.lang.RuntimeException: boom", want: true},
		{q: "*Exception", line: "at ExceptionHandler.handle", want: true},
		{q: "*Exception", line: "Exception", want: true},
		{q: "Exception*", line: "at ExceptionHandler.handle", want: true},
		{q: "Exception*", line: "java.lang.RuntimeException: boom", want: false},
		{q: "ErrorException", line: "PHP ErrorException in x.php", want: true},
		{q: "ErrorException", line: "PHP FatalErrorException in x.php", want: false},
		{q: "status*error", line: "status: 500 internal error", want: true},
		{q: "status*error", line: "status=error", want: true},
		{q: "status*error", line: "substatus=error", want: false},
		{q: "status*error", line: "status=errors", want: true},
		{q: "Gate*Client", line: "at GatewayClient.charge", want: true},
		{q: "Gate*Cli", line: "at GatewayClient.charge", want: true},
		{q: "Gate*Cli", line: "at NoGatewayClient.charge", want: false},
		{q: "status*error", line: "status=errors error", want: true},
		{q: "*error", line: "errors error", want: true},
		{q: "error", line: "errors error", want: true},
		{q: "error", line: "errors errored", want: false},
		{q: "error", line: "user_error", want: true},
		{q: "error", line: "user-error.", want: true},
		{q: "error", line: "app/error/x", want: true},
		{q: "error", line: "error.log", want: true},
		{q: "error", line: "error2", want: false},
		{q: "user_id", line: "user_id=7", want: true},
		{q: "user_id", line: "user-id=7", want: false},
		{q: "550e8400-e29b-41d4-a716-446655440000", line: "req 550e8400-e29b-41d4-a716-446655440000 done", want: true},
		{q: "550e8400-e29b-41d4-a716-446655440000", line: "req 550e8400-e29b-41d4-a716-4466554400001 done", want: false},
		{q: "550e8400-e29b-41d4-a716-446655440000", line: "req a550e8400-e29b-41d4-a716-446655440000", want: false},
		{q: "1234567890", line: "order #1234567890 paid", want: true},
		{q: "1234567890", line: "order #12345678901 paid", want: false},
		{q: "a1b2c3d*", line: "commit a1b2c3d4e5f6", want: true},
		{q: "a1b2c3d*", line: "commit 0a1b2c3d4e5f6", want: false},
		{q: "ÜBERGRÖSSE", line: "Fehler: übergrösse erkannt", want: true},
		{q: "übergrösse", line: "FEHLER: ÜBERGRÖSSE", want: true},
		{q: "ΣΟΦΙΑ", line: "σοφια", want: true},
		{q: "日本語", line: "エラー: 日本語 テキスト", want: true},
		{q: "日本語", line: "エラー: 日本語テキスト", want: false},
		{q: "Error", cs: true, line: "Error: x", want: true},
		{q: "Error", cs: true, line: "error: x", want: false},
		{q: "*Exception", cs: true, line: "RuntimeEXCEPTION", want: false},
		{q: "db timeout", line: "timeout talking to db", want: true},
		{q: "db timeout", line: "timeout talking to dbx", want: false},
		{q: `"connection refused"`, line: "dial: connection refused", want: true},
		{q: `"connection refused"`, line: "refused connection", want: false},
		{q: `"connection refused"`, line: "connection  refused", want: false},
		{q: `"status * error"`, line: "status code 500 internal error", want: true},
		{q: `"status * error"`, line: "status: 500 internal error", want: false},
		{q: `price\*2 abc`, line: "abc price*2", want: true},
		{q: `price\*2 abc`, line: "abc price22", want: false},
		{q: `say\"hi abc`, line: `abc say"hi`, want: true},
		{q: `C:\\tmp abc`, line: `abc C:\tmp`, want: true},
		{q: "abc*def*ghi", line: "abc def xyz ghi", want: true},
		{q: "abc*def*ghi", line: "abc ghi def", want: false},
		{q: "abc*abc", line: "abc", want: false},
		{q: "abc*abc", line: "abcabc", want: true},
		{q: "abc*abc", line: "abcabcd", want: true},
		{q: "abc*abc", line: "abc abc", want: true},
		{q: "foo*", line: "xfoo foo", want: true},
	}
	for _, tc := range tests {
		q, err := Parse(tc.q, tc.cs)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.q, err)
		}
		if got := q.Match(tc.line); got != tc.want {
			t.Errorf("%q cs=%v Match(%q) = %v, want %v", tc.q, tc.cs, tc.line, got, tc.want)
		}
	}
}

func TestLineScanner(t *testing.T) {
	sc := NewLineScanner(strings.NewReader("a\r\n\nb\nlast"))
	var got []string
	for sc.Scan() {
		got = append(got, sc.Text())
	}
	if want := []string{"a", "", "b", "last"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
}

// TestGrepTermsFixture runs the conformance cases shared with the daemon,
// synced in with the daemon protocol's fixtures (backend:gen-daemon).
func TestGrepTermsFixture(t *testing.T) {
	data, err := os.ReadFile("../protocol/daemon/testdata/v1/log-search-terms.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string `json:"name"`
		Terms []struct {
			Parts []string `json:"parts"`
			Start string   `json:"start"`
			End   string   `json:"end"`
		} `json:"terms"`
		CaseSensitive bool   `json:"caseSensitive"`
		Line          string `json:"line"`
		Match         bool   `json:"match"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		terms := make([]Term, len(c.Terms))
		for i, w := range c.Terms {
			terms[i] = Term{Parts: w.Parts, WordStart: w.Start == "word", WordEnd: w.End == "word"}
		}
		if got := FromTerms(terms, c.CaseSensitive).Match(c.Line); got != c.Match {
			t.Errorf("%s: Match(%q) = %v, want %v", c.Name, c.Line, got, c.Match)
		}
	}
}

func TestVisible(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain line", "plain line"},
		{"[ERR] boom", "boom"},
		{"[2026-11-25 10:00:00] [SYSTEM] run started", "run started"},
		{"[SYSTEM] run started", "run started"},
		{"[short] [SYSTEM] x", "[short] [SYSTEM] x"},
		{"[ERR] [SYSTEM] x", "[SYSTEM] x"},
		{"\x1b[31mERROR\x1b[0m: disk full", "ERROR: disk full"},
		{"[ERR] \x1b[1;33mWARN\x1b[m low", "WARN low"},
		{"\x1b[31m[ERR] x", "[ERR] x"},
		{"[OUT] [ERR] x", "[ERR] x"},
		{"[OUT] [SYSTEM] x", "[SYSTEM] x"},
		{"[OUT] [OUT] [ERR] x", "[OUT] [ERR] x"},
		{"[OUT] plain", "[OUT] plain"},
		{"\x1b]8;;https://x.test\x07link\x1b]8;;\x07", "link"},
	} {
		if got := Visible(c.in); got != c.want {
			t.Errorf("Visible(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	q, err := Parse("ERROR", false)
	if err != nil {
		t.Fatal(err)
	}
	if line := "\x1b[31mERROR\x1b[0m"; q.Match(line) || !q.Match(Visible(line)) {
		t.Fatalf("ERROR against %q: want a match only on the visible text", line)
	}
}
