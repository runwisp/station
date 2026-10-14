package eventbus

import "strings"

// Topic matching for the bus. Topics are dot-separated tokens; filters
// may use `*` (exactly one token) and a trailing `>` (one or more tokens).
// Published topics are always literal.

// tokens splits a topic/filter into its dot-separated tokens.
func tokens(topic string) []string { return strings.Split(topic, ".") }

// match reports whether the literal topic tokens satisfy the filter tokens.
func match(topicTokens, filterTokens []string) bool {
	i := 0
	for ; i < len(filterTokens); i++ {
		f := filterTokens[i]
		if f == ">" {
			// `>` is the last token and matches one or more remaining tokens.
			return i < len(topicTokens)
		}
		if i >= len(topicTokens) {
			return false
		}
		if f == "*" {
			continue
		}
		if f != topicTokens[i] {
			return false
		}
	}
	return i == len(topicTokens)
}
