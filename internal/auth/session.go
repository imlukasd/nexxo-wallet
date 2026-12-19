// nexxo-fp: fc35fa5e
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

const storeTimeout = 3 * time.Second

var tokenEncoding = base64.RawURLEncoding.Strict()

// The cookie transports the token as base64url. Only the digest of the raw
// 32 random bytes crosses the database boundary.
func newSessionToken() (string, [sha256.Size]byte) {
	var raw [32]byte
	rand.Read(raw[:])
	return tokenEncoding.EncodeToString(raw[:]), sha256.Sum256(raw[:])
}

func (s *Service) cookieName() string {
	if s.live {
		return "__Host-wallet"
	}
	return "wallet_dev"
}

func (s *Service) sessionCookie(value string) *http.Cookie {
	maxAge := 12 * 60 * 60
	if value == "" {
		maxAge = -1
	}
	return &http.Cookie{
		Name: s.cookieName(), Value: value, Path: "/", Secure: s.live,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	}
}

func (s *Service) sessionDigest(r *http.Request) []byte {
	cookies := r.CookiesNamed(s.cookieName())
	if len(cookies) != 1 || len(cookies[0].Value) != tokenEncoding.EncodedLen(32) {
		return nil
	}
	raw, err := tokenEncoding.DecodeString(cookies[0].Value)
	if err != nil || len(raw) != 32 {
		return nil
	}
	digest := sha256.Sum256(raw)
	return digest[:]
}

// Resolve implements edge.Resolve. Only an unexpired server-side session supplies identity.
func (s *Service) Resolve(r *http.Request) (edge.User, error) {
	digest := s.sessionDigest(r)
	if digest == nil {
		return edge.User{}, edge.ErrUnauthorized
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	var u edge.User
	err := s.pool.QueryRow(ctx, `
        SELECT u.id::text, u.handle
        FROM app.sessions AS s JOIN app.users AS u ON u.id = s.user_id
        WHERE s.token_digest = $1 AND s.expires_at > clock_timestamp()`, digest).Scan(&u.ID, &u.Handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return edge.User{}, edge.ErrUnauthorized
	}
	if err != nil {
		return edge.User{}, err
	}
	return u, nil
}

type sessionWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Login runs one atomic statement on the pool. Signup must pass the same
// transaction that inserted the user so a failed rotation also undoes funding.
func rotate(ctx context.Context, db sessionWriter, old []byte, userID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	token, digest := newSessionToken()
	tag, err := db.Exec(ctx, `
        WITH revoked AS (
            DELETE FROM app.sessions WHERE token_digest = $1
        )
        INSERT INTO app.sessions(token_digest,user_id) VALUES ($2,$3)`, old, digest[:], userID)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", errors.New("session not created")
	}
	return token, nil
}

func (s *Service) revoke(ctx context.Context, digest []byte) error {
	if digest == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	_, err := s.pool.Exec(ctx, "DELETE FROM app.sessions WHERE token_digest = $1", digest)
	return err
}
