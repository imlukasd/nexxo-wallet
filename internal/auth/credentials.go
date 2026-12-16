// nexxo-fp: 86177bdb
package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

var (
	errInvalidPassword = errors.New("invalid new password")
	errInvalidPHC      = errors.New("invalid password record")
	errBusy            = errors.New("password hashing at capacity")

	phcBase64 = base64.RawStdEncoding.Strict()
	phcPrefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, argonMemoryKiB, argonIterations, argonParallelism)
	// Unknown handles still pay the verification cost. Login also requires a real user.
	dummyPHC = encodePHC([passwordSaltBytes]byte{}, [passwordHashBytes]byte{})
)

func encodePHC(salt [passwordSaltBytes]byte, hash [passwordHashBytes]byte) string {
	return phcPrefix + phcBase64.EncodeToString(salt[:]) + "$" + phcBase64.EncodeToString(hash[:])
}

// Only the exact local policy may reach Argon2. Never use costs supplied by a record.
func decodePHC(encoded string, salt *[passwordSaltBytes]byte, hash *[passwordHashBytes]byte) error {
	if len(encoded) != len(dummyPHC) || !strings.HasPrefix(encoded, phcPrefix) {
		return errInvalidPHC
	}
	a, b, ok := strings.Cut(encoded[len(phcPrefix):], "$")
	if !ok || len(a) != phcBase64.EncodedLen(len(salt)) || len(b) != phcBase64.EncodedLen(len(hash)) {
		return errInvalidPHC
	}
	if n, err := phcBase64.Decode(salt[:], []byte(a)); err != nil || n != len(salt) {
		return errInvalidPHC
	}
	if n, err := phcBase64.Decode(hash[:], []byte(b)); err != nil || n != len(hash) {
		return errInvalidPHC
	}
	return nil
}

// Do not queue requests behind a saturated hash budget. Argon2 cannot be
// interrupted, so a canceled caller keeps its slot until the work completes.
func (s *Service) withHashSlot(ctx context.Context, work func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errBusy
	}
	work()
	return ctx.Err()
}

func (s *Service) hashPassword(ctx context.Context, raw string) (string, error) {
	normalized, ok := normalizeNewPassword(raw)
	if !ok {
		return "", errInvalidPassword
	}
	var encoded string
	err := s.withHashSlot(ctx, func() {
		encoded = encodePHC(newPasswordHash(normalized))
	})
	if err != nil {
		return "", err
	}
	return encoded, nil
}

func (s *Service) verifyPassword(ctx context.Context, raw, encoded string) (bool, error) {
	var salt [passwordSaltBytes]byte
	var expected [passwordHashBytes]byte
	if err := decodePHC(encoded, &salt, &expected); err != nil {
		return false, err
	}
	var match bool
	err := s.withHashSlot(ctx, func() {
		actual := derivePasswordHash(norm.NFC.String(raw), salt)
		match = subtle.ConstantTimeCompare(actual[:], expected[:]) == 1
	})
	return match && err == nil, err
}
