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

