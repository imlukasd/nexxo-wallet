// nexxo-fp: 8f9b056e
package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

var errHandleTaken = errors.New("handle already in use")

func (s *Service) signup(w http.ResponseWriter, r *http.Request) {
	body, _, ok := s.readCredentials(w, r, &s.signupAddresses, 10)
	if !ok {
		return
	}
	if reservedHandle(body.Handle) {
		edge.Fail(w, http.StatusConflict, "handle_taken")
		return
	}
	// Argon2 shares the login budget and must finish before acquiring a connection.
	phc, err := s.hashPassword(r.Context(), *body.Password)
	if errors.Is(err, errInvalidPassword) {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	user, token, err := s.createUser(r.Context(), body.Handle, phc, s.sessionDigest(r))
	if errors.Is(err, errHandleTaken) {
		edge.Fail(w, http.StatusConflict, "handle_taken")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.SetCookie(w, s.sessionCookie(token))
	edge.JSON(w, http.StatusCreated, identityResponse{user})
}

func (s *Service) createUser(ctx context.Context, handle, phc string, old []byte) (user edge.User, token string, err error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return edge.User{}, "", err
	}
	defer func() {
		// A disconnected client must not prevent cleanup. pgx discards a
		// broken connection and returns ErrTxClosed after a completed commit.
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if rollbackErr := tx.Rollback(cleanup); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, rollbackErr)
		}
	}()

	// Bound server-side waits below the Go deadline, even if cancellation
	// cannot reach the backend. LOCAL keeps these settings out of the pool.
	if _, err = tx.Exec(ctx, `
        SET LOCAL lock_timeout = '2s';
        SET LOCAL statement_timeout = '2500ms'`); err != nil {
		return edge.User{}, "", err
	}

	// The AFTER INSERT trigger provisions the wallet and its single opening credit.
	var version int
	err = tx.QueryRow(ctx, `
        INSERT INTO app.users(handle, password_phc) VALUES ($1, $2)
        RETURNING id::text, handle, auth_version`, handle, phc).Scan(&user.ID, &user.Handle, &version)
	if err != nil {
		var dbErr *pgconn.PgError
		if errors.As(err, &dbErr) && dbErr.Code == "23505" && dbErr.SchemaName == "app" &&
			dbErr.TableName == "users" && dbErr.ConstraintName == "users_handle_key" {
			return edge.User{}, "", errHandleTaken
		}
		return edge.User{}, "", err
	}
	token, err = rotate(ctx, tx, old, user.ID, version)
	if err != nil {
		return edge.User{}, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return edge.User{}, "", err
	}
	return user, token, nil
}
