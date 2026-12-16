// nexxo-fp: 7cea6c5c
package auth

import (
	"strings"
	"testing"
)

func TestNormalizeNewPasswordCountsAfterNFC(t *testing.T) {
	const decomposed = "e\u0301"

	// 15 code points before NFC, 14 after it. The normalized UTF-8 still takes 15 bytes.
	if _, ok := normalizeNewPassword(strings.Repeat("a", 13) + decomposed); ok {
		t.Fatal("accepted a new password with only 14 code points after NFC")
	}

	prefix := strings.Repeat("a", 14)
	got, ok := normalizeNewPassword(prefix + decomposed)
	if !ok {
		t.Fatal("rejected a new password with exactly 15 code points after NFC")
	}
	if got != prefix+"\u00e9" {
		t.Fatal("returned a password that was not normalized to NFC")
	}
}
