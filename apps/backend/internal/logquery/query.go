// Package logquery parses and matches the log search query language that the
// station's indexed search and the daemons' log:search share.
//
// Query text. Terms are separated by whitespace, and a line matches when it
// contains every term, in any order. "..." makes one term that holds spaces.
// A backslash escapes *, " and \; any other backslash is literal. An
// unescaped * matches any characters on the line, none included.
//
// Words. A word char is a Unicode letter or digit (unicode.IsLetter,
// unicode.IsDigit); everything else separates words. A term that does not
// begin with * and whose first rune is a word char must start at a word start
// (Term.WordStart). A term without any * whose last rune is a word char must
// also end at a word end (Term.WordEnd); a term with a * may run on into a
// longer word, so Gate*Cli finds GatewayClient.
//
// Case. Unless case-sensitive, parts are folded with strings.ToLower when the
// query is parsed and each line is folded the same way before matching.
// strings.ToLower maps rune for rune and never turns a word char into a
// separator or back, so folding keeps word boundaries where they were. Index
// keys are always folded.
//
// Lines. A stored log is split and numbered the way the station's stored-log
// search does it (dispatchmgmt scanStoredPart), and NewLineScanner builds that
// scanner: bufio.ScanLines splits at '\n' and drops one trailing '\r', a last
// line without '\n' still counts, and a line longer than MaxLineBytes fails
// the scan. Lines are numbered from 0 in log order, continuing across a
// streamed log's parts. A line is matched by its Visible text, without its
// stream prefix and ANSI escapes, as the daemons match it; hits still show the
// line as stored. The index tokenizes the same text, so what Match sees and
// what the index holds never differ.
package logquery

import (
	"bufio"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Query limits; past them Parse refuses the query.
const (
	maxQueryBytes = 256
	maxTerms      = 8
	minWordRunes  = 3
)

// MaxLineBytes is the longest stored line a scan accepts, as in the
// station's stored-log search.
const MaxLineBytes = 4 << 20

// ParseError is a query Parse refuses. Its text is fit to show the user.
type ParseError string

func (e ParseError) Error() string { return string(e) }

// The queries Parse refuses.
const (
	ErrNoWord            ParseError = "the query needs a word of at least 3 letters or digits"
	ErrTooManyTerms      ParseError = "the query has more than 8 terms"
	ErrTooLong           ParseError = "the query is longer than 256 bytes"
	ErrUnterminatedQuote ParseError = "the query has an unterminated quote"
)

// Term is one compiled term in its wire form (log:search's LogSearchTerm).
// Parts are the literal pieces between unescaped *s, in order and never
// empty, already folded unless the query is case-sensitive.
type Term struct {
	Parts     []string `json:"parts"`
	WordStart bool     `json:"wordStart"`
	WordEnd   bool     `json:"wordEnd"`
}

// Keys are one term's index keys, all folded. A line the term matches holds
// every word in Words as a whole word and every trigram in Trigrams inside
// one of its words.
type Keys struct {
	Words    []string // whole words of 3 or more runes
	Trigrams []string // 3 consecutive runes of a word; never crosses a word boundary
}

// Query is a parsed query. The zero Query has no terms and matches every line.
type Query struct {
	terms         []Term
	keys          []Keys
	caseSensitive bool
}

// Parse compiles q. Errors are ParseErrors.
func Parse(q string, caseSensitive bool) (Query, error) {
	if len(q) > maxQueryBytes {
		return Query{}, ErrTooLong
	}
	var (
		terms  []Term
		b      termBuilder
		quoted bool
	)
	for i := 0; i < len(q); {
		r, n := utf8.DecodeRuneInString(q[i:])
		raw := q[i : i+n]
		i += n
		switch {
		case r == '\\' && i < len(q) && strings.IndexByte(`*"\`, q[i]) >= 0:
			b.lit(q[i : i+1])
			i++
		case r == '"':
			quoted = !quoted
		case r == '*':
			b.star()
		case !quoted && unicode.IsSpace(r):
			terms = b.end(terms, caseSensitive)
		default:
			b.lit(raw)
		}
	}
	if quoted {
		return Query{}, ErrUnterminatedQuote
	}
	terms = b.end(terms, caseSensitive)
	if len(terms) > maxTerms {
		return Query{}, ErrTooManyTerms
	}
	query := FromTerms(terms, caseSensitive)
	for _, k := range query.keys {
		if len(k.Words)+len(k.Trigrams) > 0 {
			return query, nil
		}
	}
	return Query{}, ErrNoWord
}

// FromTerms builds a Query from wire terms, as a daemon receives them,
// lowercasing their parts unless caseSensitive. Nothing is validated.
func FromTerms(terms []Term, caseSensitive bool) Query {
	q := Query{terms: terms, caseSensitive: caseSensitive, keys: make([]Keys, len(terms))}
	if !caseSensitive {
		q.terms = make([]Term, len(terms))
		for i, t := range terms {
			t.Parts = slices.Clone(t.Parts)
			for j, p := range t.Parts {
				t.Parts[j] = strings.ToLower(p)
			}
			q.terms[i] = t
		}
	}
	for i, t := range q.terms {
		q.keys[i] = termKeys(t)
	}
	return q
}

// Terms returns the wire form, in query order.
func (q Query) Terms() []Term { return q.terms }

// Keys returns the index keys of each term, in the order of Terms.
func (q Query) Keys() []Keys { return q.keys }

// NewLineScanner splits a stored log into lines as the package doc describes.
func NewLineScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), MaxLineBytes)
	return sc
}

// termBuilder collects one term while Parse scans it.
type termBuilder struct {
	parts               []string
	cur                 strings.Builder
	seenLit             bool // a literal was seen
	leadStar, trailStar bool
}

func (b *termBuilder) lit(s string) {
	b.cur.WriteString(s)
	b.seenLit, b.trailStar = true, false
}

func (b *termBuilder) star() {
	if !b.seenLit {
		b.leadStar = true
	}
	b.flush()
	b.trailStar = true
}

func (b *termBuilder) flush() {
	if b.cur.Len() > 0 {
		b.parts = append(b.parts, b.cur.String())
		b.cur.Reset()
	}
}

// end appends the finished term to terms, unless it has no literal (it would
// match every line), and resets b.
func (b *termBuilder) end(terms []Term, caseSensitive bool) []Term {
	b.flush()
	parts := b.parts
	if len(parts) > 0 {
		first, _ := utf8.DecodeRuneInString(parts[0])
		last, _ := utf8.DecodeLastRuneInString(parts[len(parts)-1])
		if !caseSensitive {
			for i, p := range parts {
				parts[i] = strings.ToLower(p)
			}
		}
		terms = append(terms, Term{
			Parts:     parts,
			WordStart: !b.leadStar && isWord(first),
			WordEnd:   !b.leadStar && !b.trailStar && len(parts) == 1 && isWord(last),
		})
	}
	*b = termBuilder{}
	return terms
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// termKeys derives a term's keys. A word bounded on both sides, by a
// separator inside its part or by an anchored term edge, is a word key; a
// word touching a * gives its trigrams, as only part of it is known.
func termKeys(t Term) Keys {
	var k Keys
	for i, p := range t.Parts {
		rs := []rune(strings.ToLower(p))
		for a := 0; a < len(rs); {
			if !isWord(rs[a]) {
				a++
				continue
			}
			b := a
			for b < len(rs) && isWord(rs[b]) {
				b++
			}
			left := a > 0 || (i == 0 && t.WordStart)
			right := b < len(rs) || (i == len(t.Parts)-1 && t.WordEnd)
			switch {
			case b-a < minWordRunes:
			case left && right:
				k.Words = addKey(k.Words, string(rs[a:b]))
			default:
				for j := a; j+3 <= b; j++ {
					k.Trigrams = addKey(k.Trigrams, string(rs[j:j+3]))
				}
			}
			a = b
		}
	}
	return k
}

func addKey(keys []string, k string) []string {
	for _, have := range keys {
		if have == k {
			return keys
		}
	}
	return append(keys, k)
}
