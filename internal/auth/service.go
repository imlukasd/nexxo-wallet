// nexxo-fp: 9f123b90
// Package auth verifies credentials and resolves opaque wallet sessions.
package auth

import (
	"net/netip"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Service owns the per-instance limits. Share one instance across all auth routes.
type Service struct {
	// TrustedProxies is set once before serving. Red checkpoint: not used yet.
	TrustedProxies []netip.Prefix

	pool            *pgxpool.Pool
	live            bool
	slots           chan struct{}
	loginAddresses  attemptLimiter
	signupAddresses attemptLimiter
	pairs           attemptLimiter // handle and client network
	handles         attemptLimiter // handle across all networks
}

func New(pool *pgxpool.Pool, live bool) *Service {
	// At most two active Argon2id hashes (19 MiB each), including dummy checks.
	// Measured with default GC settings: about 29–38 MiB of peak RSS per slot.
	return &Service{pool: pool, live: live, slots: make(chan struct{}, 2)}
}
