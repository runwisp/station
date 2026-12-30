package logquery

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Match reports whether line matches every term. Pass the line's Visible
// text. Unless the query is case-sensitive, line is folded with
// strings.ToLower first.
func (q Query) Match(line string) bool {
	if !q.caseSensitive {
		line = strings.ToLower(line)
	}
	for _, t := range q.terms {
		if !t.match(line) {
			return false
		}
	}
	return true
}

// match is one term against an already folded line. With one part every
// occurrence is tried until both word constraints hold. Otherwise the first
// part takes its leftmost occurrence that starts a word, the middle parts
// follow leftmost in order without overlap, and every later occurrence of
// the last part is tried until one ends a word. Leftmost choices leave the
// most room for what follows, so this misses no match.
func (t Term) match(line string) bool {
	if len(t.Parts) == 0 {
		return true
	}
	first, last := t.Parts[0], t.Parts[len(t.Parts)-1]
	if len(t.Parts) == 1 {
		for i := index(line, first, 0); i >= 0; i = index(line, first, i+1) {
			if (!t.WordStart || startsWord(line, i)) && (!t.WordEnd || endsWord(line, i+len(first))) {
				return true
			}
		}
		return false
	}
	i := index(line, first, 0)
	for t.WordStart && i >= 0 && !startsWord(line, i) {
		i = index(line, first, i+1)
	}
	if i < 0 {
		return false
	}
	pos := i + len(first)
	for _, p := range t.Parts[1 : len(t.Parts)-1] {
		if pos = index(line, p, pos); pos < 0 {
			return false
		}
		pos += len(p)
	}
	for j := index(line, last, pos); j >= 0; j = index(line, last, j+1) {
		if !t.WordEnd || endsWord(line, j+len(last)) {
			return true
		}
	}
	return false
}

// index is the first occurrence of p in s at or after from, or -1.
func index(s, p string, from int) int {
	if from > len(s) {
		return -1
	}
	if j := strings.Index(s[from:], p); j >= 0 {
		return from + j
	}
	return -1
}

// startsWord reports whether offset i of s is at the line start or after a
// non-word rune.
func startsWord(s string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !isWord(r)
}

// endsWord reports whether offset i of s is at the line end or before a
// non-word rune.
func endsWord(s string, i int) bool {
	if i == len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return !isWord(r)
}

// Visible returns the text of a stored line that a query is matched against,
// as the daemon's log:search does: the line's SplitStream text with its ANSI
// escape sequences stripped, so colour codes don't split words.
func Visible(line string) string {
	_, line = SplitStream(line)
	if strings.IndexByte(line, 0x1b) < 0 {
		return line
	}
	return ansi.Strip(line)
}

// SplitStream reads a stored line's stream from its prefix and returns its
// text without it, as the daemons do: the stderr prefix "[ERR] ", or a system
// line's "[SYSTEM] " with the "[<timestamp>] " before it, is removed. "[OUT] "
// is on a line of stdout that would otherwise read as another stream's; on any
// other line it is what the program printed.
func SplitStream(line string) (stream, text string) {
	if rest, ok := strings.CutPrefix(line, "[OUT] "); ok {
		inner := rest
		for ok {
			inner, ok = strings.CutPrefix(inner, "[OUT] ")
		}
		if stream, _ := SplitStream(inner); stream != "stdout" {
			return "stdout", rest
		}
		return "stdout", line
	}
	if rest, ok := strings.CutPrefix(line, "[ERR] "); ok {
		return "stderr", rest
	}
	if rest, ok := systemText(line); ok {
		return "system", rest
	}
	return "stdout", line
}

// systemText strips a system line's prefix. A bracketed head of 19 or more
// bytes before "[SYSTEM] " is taken for its timestamp.
func systemText(line string) (string, bool) {
	rest := line
	if end := strings.Index(rest, "] "); end > 0 && rest[0] == '[' {
		if head := rest[1:end]; head != "SYSTEM" && len(head) >= 19 {
			rest = rest[end+2:]
		}
	}
	return strings.CutPrefix(rest, "[SYSTEM] ")
}
