// Package moderation provides sensitive-word filtering for content moderation
// (synchronous): a word-list hit rejects the write.
// Word-list source: config Moderation.BlockedWords (falls back to the built-in
// default table when empty); matching is case-insensitive substring
// containment, returning the first offending word so callers can surface it to the user.
package moderation

import (
	"strings"
)

// DefaultBlockedWords is the built-in default sensitive-word list (a
// demo-grade minimal set; overridden by config in production).
// Words are chosen to avoid seed data and normal demo copy so the
// out-of-the-box behavior does not false-positive.
var DefaultBlockedWords = []string{"赌博", "诈骗", "外挂", "代练"} // i18n-keep

// NormalizeWords normalizes the word list: trim whitespace, lowercase, dedupe (stable order).
func NormalizeWords(words []string) []string {
	seen := make(map[string]bool, len(words))
	out := make([]string, 0, len(words))
	for _, w := range words {
		n := strings.ToLower(strings.TrimSpace(w))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// FirstHit returns the first sensitive word hit in text (case-insensitive); ok=false on no hit.
func FirstHit(words []string, text string) (string, bool) {
	lower := strings.ToLower(text)
	for _, w := range words {
		if w == "" {
			continue
		}
		if strings.Contains(lower, w) {
			return w, true
		}
	}
	return "", false
}
