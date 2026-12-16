// nexxo-fp: 3a98eb60
package auth

import (
	"crypto/rand"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB    = 19 * 1024
	argonIterations   = 2
	argonParallelism  = 1
	passwordSaltBytes = 16
	passwordHashBytes = 32
)

// newPasswordHash derives a hash for an NFC-normalized password using a fresh salt.
func newPasswordHash(normalized string) ([passwordSaltBytes]byte, [passwordHashBytes]byte) {
	var salt [passwordSaltBytes]byte
	rand.Read(salt[:])
	return salt, derivePasswordHash(normalized, salt)
}

func derivePasswordHash(normalized string, salt [passwordSaltBytes]byte) [passwordHashBytes]byte {
	key := argon2.IDKey([]byte(normalized), salt[:], argonIterations, argonMemoryKiB, argonParallelism, passwordHashBytes)
	return [passwordHashBytes]byte(key)
}
