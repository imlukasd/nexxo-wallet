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

type liveSession struct {
	user    edge.User
	version int
	seconds int  // until it ends without further use
	stale   bool // the last recorded use is over a minute old
}

// Resolve implements edge.Resolve for the protected routes. Using one of them
// extends the idle limit, but never the absolute one. A stale tab of another
// user is refused by the guard, so it does not count as use.
func (s *Service) Resolve(r *http.Request) (edge.User, error) {
	current, err := s.session(r)
	if err != nil {
		return edge.User{}, err
	}
	if current.stale && r.Header.Get("X-Actor-ID") == current.user.ID {
		ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
		defer cancel()
		if _, err := s.pool.Exec(ctx, "SELECT app.touch_session($1)", s.sessionDigest(r)); err != nil {
			return edge.User{}, err
		}
	}
	return current.user, nil
}

// session reads the caller's session without extending it. Only a live
// server-side session supplies identity.
func (s *Service) session(r *http.Request) (liveSession, error) {
	digest := s.sessionDigest(r)
	if digest == nil {
		return liveSession{}, edge.ErrUnauthorized
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	var l liveSession
	err := s.pool.QueryRow(ctx, `
        SELECT user_id::text, handle, auth_version,
               greatest(0, floor(extract(epoch FROM ends_at - clock_timestamp())))::int,
               last_seen_at < clock_timestamp() - interval '1 minute'
        FROM app.live_sessions WHERE token_digest = $1`, digest).Scan(&l.user.ID, &l.user.Handle, &l.version, &l.seconds, &l.stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return liveSession{}, edge.ErrUnauthorized
	}
	return l, err
}

type sessionWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Login runs one atomic statement on the pool. Signup must pass the same
// transaction that inserted the user so a failed rotation also undoes funding.
// The version comes with the verified password. If it is outdated, the sign-in
// used a password that no longer counts, and nothing changes.
func rotate(ctx context.Context, db sessionWriter, old []byte, userID string, version int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	token, digest := newSessionToken()
	tag, err := db.Exec(ctx, `
        WITH verified AS (
            SELECT id, auth_version FROM app.users WHERE id = $3 AND auth_version = $4
        ), revoked AS (
            DELETE FROM app.sessions WHERE token_digest = $1 AND EXISTS (SELECT FROM verified)
        )
        INSERT INTO app.sessions(token_digest,user_id,auth_version)
        SELECT $2, id, auth_version FROM verified`, old, digest[:], userID, version)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", edge.ErrUnauthorized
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
