// nexxo-fp: a32f5e8b
package auth

import (
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// normalizeNewPassword applies the enrollment length policy after NFC normalization.
func normalizeNewPassword(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	normalized := passwordNFC(raw)
	count := utf8.RuneCountInString(normalized)
	if count < 15 || count > 128 {
		return "", false
	}
	return normalized, true
}

// passwordNFC uses the same NFC as the browser. x/text also enforces stream
// safety by inserting U+034F after 30 non-starters. Removing every U+034F
// would erase literal password characters and miss ordering across the split.
func passwordNFC(raw string) string {
	normalized := norm.NFC.String(raw)
	if !strings.ContainsRune(normalized, '\u034f') {
		return normalized
	}

	// UAX #15, canonical decomposition and ordering. Decompose one scalar at
	// a time so x/text cannot insert a boundary. The HTTP body is bounded.
	type point struct {
		r   rune
		ccc uint8
	}
	points := make([]point, 0, utf8.RuneCountInString(raw))
	for _, r := range raw {
		for _, d := range norm.NFD.String(string(r)) {
			points = append(points, point{d, norm.NFD.PropertiesString(string(d)).CCC()})
		}
	}
	start := 0
	for i := 0; i <= len(points); i++ {
		if i == len(points) || points[i].ccc == 0 {
			slices.SortStableFunc(points[start:i], func(a, b point) int {
				return int(a.ccc) - int(b.ccc)
			})
			start = i + 1
		}
	}

	// Compose unblocked pairs using the library's Unicode tables, including
	// Hangul. Only unconsumed marks block later composition with the starter.
	out := make([]rune, 0, len(points))
	starter := -1
	var last uint8
	for _, p := range points {
		if starter >= 0 && (last == 0 || last < p.ccc) {
			pair := norm.NFC.String(string(out[starter]) + string(p.r))
			if r, size := utf8.DecodeRuneInString(pair); size == len(pair) {
				out[starter] = r
				continue
			}
		}
		if p.ccc == 0 {
			starter = len(out)
		}
		out = append(out, p.r)
		last = p.ccc
	}
	return string(out)
}
