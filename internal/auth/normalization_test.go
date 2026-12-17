// nexxo-fp: 207d619a
package auth

import (
	"strings"
	"testing"
)

func TestNFCCombiningMarks(t *testing.T) {
	// U+0305 has no composition with x. None of these marks disappear in NFC.
	prefix := strings.Repeat("x", 97)
	marks := strings.Repeat("\u0305", 30)
	atLimit := prefix + marks + "\u0305"
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"127 points", prefix + marks, prefix + marks},
		{"128 points", atLimit, atLimit},
		{"129 points", atLimit + "\u0305", ""},
		{"explicit joiner", prefix[1:] + marks + "\u034f\u0305", prefix[1:] + marks + "\u034f\u0305"},
		// U+0323 sorts before all the overlines, even across the 30-mark boundary.
		{"canonical order", prefix + marks + "\u0323", prefix + "\u0323" + marks},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := normalizeNewPassword(tc.raw)
			if ok != (tc.want != "") || got != tc.want {
				t.Fatalf("NFC mismatch: accepted=%v, want accepted=%v and exact normalized bytes", ok, tc.want != "")
			}
		})
	}
}

func TestLoginMatchesStandardNFC(t *testing.T) {
	// Build the stored hash independently of the enrollment normalizer.
	prefix := strings.Repeat("x", 96) + strings.Repeat("\u0305", 30)
	plain := prefix + "\u0305"
	withJoiner := prefix + "\u034f\u0305"
	s := New(nil, false)
	for _, stored := range []string{plain, withJoiner} {
		encoded := encodePHC(newPasswordHash(stored))
		for _, input := range []string{plain, withJoiner} {
			match, err := s.verifyPassword(t.Context(), input, encoded)
			if err != nil || match != (stored == input) {
				t.Errorf("login did not preserve joiner distinction: match=%v, want %v, error=%v", match, stored == input, err)
			}
		}
	}
}
