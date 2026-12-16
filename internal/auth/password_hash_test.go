// nexxo-fp: e9c8bc38
package auth

import (
	"crypto/subtle"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestNewPasswordHashUsesDistinctSalts(t *testing.T) {
	normalized := strings.Repeat("\u00e9", 15)
	saltA, hashA := newPasswordHash(normalized)
	saltB, hashB := newPasswordHash(normalized)

	if saltA == saltB {
		t.Fatal("reused a salt for the same password")
	}
	if subtle.ConstantTimeCompare(hashA[:], hashB[:]) == 1 {
		t.Fatal("different salts produced identical hashes")
	}

	// Recompute with the policy in docs/security.md, independent of production constants.
	check := func(salt [16]byte, hash [32]byte) {
		t.Helper()
		want := argon2.IDKey([]byte(normalized), salt[:], 2, 19*1024, 1, 32)
		if subtle.ConstantTimeCompare(hash[:], want) != 1 {
			t.Error("hash does not match Argon2id for the supplied password and salt")
		}
	}
	check(saltA, hashA)
	check(saltB, hashB)
}
