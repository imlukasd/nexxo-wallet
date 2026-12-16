// nexxo-fp: a32f5e8b
package auth

import (
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// normalizeNewPassword applies the enrollment length policy after NFC normalization.
func normalizeNewPassword(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	normalized := norm.NFC.String(raw)
	count := utf8.RuneCountInString(normalized)
	if count < 15 || count > 128 {
		return "", false
	}
	return normalized, true
}
