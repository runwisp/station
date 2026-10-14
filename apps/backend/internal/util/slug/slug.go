// Package slug normalizes user-facing strings into URL-safe identifiers.
//
// Used by orgmgmt to derive an org ID from the requested org name.
package slug

import "strings"

// Make lowercases s, replaces any run of non-[a-z0-9] characters with a
// single dash, and trims leading/trailing dashes. Empty or fully-degenerate
// inputs fall back to "org".
func Make(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))

	var b strings.Builder
	b.Grow(len(s))
	prevDash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
			prevDash = false
		default:
			if b.Len() == 0 || prevDash {
				continue
			}
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "org"
	}
	return out
}
