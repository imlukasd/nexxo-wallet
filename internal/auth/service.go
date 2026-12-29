// nexxo-fp: 9f123b90
// Package auth verifies credentials and resolves opaque wallet sessions.
package auth

import (
	"net/netip"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Service owns the per-instance limits. Share one instance across all auth routes.
type Service struct {
	// TrustedProxies are the ingress ranges whose client address is believed.
	// Set it before serving. Empty means clients connect directly.
	TrustedProxies []netip.Prefix
	// RealIP reads the client from X-Real-IP instead of X-Forwarded-For.
	RealIP bool
	// AgentEndpoint is the address an AI assistant connects to. Empty means that
	// this server has none, and no token can be created.
	AgentEndpoint string
	// Origin is the public address of the wallet. Never taken from a request.
	Origin string

	pool            *pgxpool.Pool
	live            bool
	slots           chan struct{}
	tokenSlots      chan struct{}
	loginAddresses  attemptLimiter
	signupAddresses attemptLimiter
	tokenAddresses  attemptLimiter
	pairs           attemptLimiter // handle and client network
	handles         attemptLimiter // handle across all networks
}

func New(pool *pgxpool.Pool, live bool) *Service {
	// At most two active Argon2id hashes (19 MiB each), including dummy checks.
	// Measured with default GC settings: about 29–38 MiB of peak RSS per slot.
	return &Service{pool: pool, live: live, slots: make(chan struct{}, 2), tokenSlots: make(chan struct{}, tokenSlots)}
}
