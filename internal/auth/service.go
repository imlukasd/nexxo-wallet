// nexxo-fp: 9f123b90
// Package auth verifies credentials and resolves opaque wallet sessions.
package auth

import "github.com/jackc/pgx/v5/pgxpool"

// Service owns the per-instance limits. Share one instance across all auth routes.
type Service struct {
	pool            *pgxpool.Pool
	live            bool
	slots           chan struct{}
	loginAddresses  attemptLimiter
	signupAddresses attemptLimiter
	handles         attemptLimiter
}

func New(pool *pgxpool.Pool, live bool) *Service {
	// At most two active 19 MiB Argon2 working sets, including dummy checks.
	return &Service{pool: pool, live: live, slots: make(chan struct{}, 2)}
}
