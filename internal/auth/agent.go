// nexxo-fp: dace8237
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

// The prefix lets people and secret scanners recognise a token. internal/agent
// reads the same form.
const agentTokenPrefix = "nxw_"

var tokenID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type agentConnection struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func (s *Service) agentTokens(w http.ResponseWriter, r *http.Request, user edge.User) {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	rows, _ := s.pool.Query(ctx, `SELECT id::text, name, created_at, expires_at, last_used_at
        FROM app.agent_connections WHERE user_id = $1 ORDER BY created_at, id`, user.ID)
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c agentConnection, err error) {
		err = row.Scan(&c.ID, &c.Name, &c.CreatedAt, &c.ExpiresAt, &c.LastUsedAt)
		c.CreatedAt, c.ExpiresAt = c.CreatedAt.UTC(), c.ExpiresAt.UTC()
		if c.LastUsedAt != nil {
			*c.LastUsedAt = c.LastUsedAt.UTC()
		}
		return c, err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	var endpoint *string
	if s.AgentEndpoint != "" {
		endpoint = &s.AgentEndpoint
	}
	edge.JSON(w, http.StatusOK, struct {
		Endpoint *string           `json:"endpoint"`
		Items    []agentConnection `json:"items"`
	}{endpoint, items})
}

type agentRequest struct {
	Password *string `json:"password"`
	Name     *string `json:"name"`
}

// createAgentToken asks for the password, so a stolen session alone cannot open
// a door that outlives it. The token is in this answer and nowhere else.
func (s *Service) createAgentToken(w http.ResponseWriter, r *http.Request, user edge.User) {
	if s.AgentEndpoint == "" {
		event(w, r, "assistant_off", http.StatusServiceUnavailable)
		edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	network, ok := s.admitNetwork(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	var body agentRequest
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if body.Password == nil || body.Name == nil || !validName(*body.Name) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	version, ok := s.confirmPassword(w, r, user.Handle, network, *body.Password)
	if !ok {
		return
	}
	var raw [32]byte
	rand.Read(raw[:])
	digest := sha256.Sum256(raw[:])
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	made := struct {
		agentConnection
		Token string `json:"token"`
	}{agentConnection{Name: *body.Name}, agentTokenPrefix + tokenEncoding.EncodeToString(raw[:])}
	err := s.pool.QueryRow(ctx, "SELECT id::text, created_at, expires_at FROM app.create_agent_token($1,$2,$3,$4)",
		s.sessionDigest(r), version, digest[:], made.Name).Scan(&made.ID, &made.CreatedAt, &made.ExpiresAt)
	var rejected *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, r, edge.ErrUnauthorized)
	case errors.As(err, &rejected) && rejected.Code == "AG002":
		event(w, r, "too_many_tokens", http.StatusConflict)
		edge.Fail(w, http.StatusConflict, "too_many_tokens")
	case err != nil:
		fail(w, r, err)
	default:
		made.CreatedAt, made.ExpiresAt = made.CreatedAt.UTC(), made.ExpiresAt.UTC()
		done(w, r, "agent_token_created", http.StatusCreated)
		edge.JSON(w, http.StatusCreated, made)
	}
}

// validName accepts one readable line of up to 40 characters.
func validName(name string) bool {
	size := 0
	for _, char := range name {
		if !unicode.IsPrint(char) {
			return false
		}
		size++
	}
	return size <= 40 && name != "" && strings.TrimSpace(name) == name
}

func (s *Service) revokeAgentToken(w http.ResponseWriter, r *http.Request, _ edge.User) {
	var body struct {
		ID *string `json:"id"`
	}
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if body.ID == nil || !tokenID.MatchString(*body.ID) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.endSessions(r, "SELECT app.revoke_agent_token($1,$2)", *body.ID); err != nil {
		fail(w, r, err)
		return
	}
	done(w, r, "agent_token_revoked", http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}
