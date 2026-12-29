// nexxo-fp: ab3b6ed1
package money

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"nexxo.local/wallet/internal/edge"
)

var (
	errKeyReused = errors.New("intent key already used with different fields")
	errUncertain = errors.New("unconfirmed transfer commit")
)

type payment struct {
	actor, key, to string
	amount         int64
	pinVersion     *int // the PIN that approved it, or nil for a decided key
}

type receipt struct {
	ID       string `json:"id"`
	ActorID  string `json:"actorId"`
	Key      string `json:"key"`
	To       string `json:"to"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Outcome  string `json:"outcome"`
}

type receiptReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// An empty ID is used only when the caller knows just the actor and key.
func readReceipt(ctx context.Context, db receiptReader, actor, key, id string) (receipt, error) {
	var r receipt
	err := db.QueryRow(ctx, `
        SELECT id::text, debit::text, k::text, target, amount::text, outcome
        FROM app.receipts
        WHERE debit=$1 AND k=$2 AND ($3::text='' OR id::text=$3)`, actor, key, id).
		Scan(&r.ID, &r.ActorID, &r.Key, &r.To, &r.Amount, &r.Outcome)
	if err != nil {
		return receipt{}, err
	}
	if r.ActorID != actor || r.Key != key || (id != "" && r.ID != id) ||
		!uuid.MatchString(r.ID) || !handle.MatchString(r.To) || !amountVND.MatchString(r.Amount) {
		return receipt{}, errIntegrity
	}
	switch r.Outcome {
	case "posted", "self_transfer", "recipient_not_found", "insufficient_funds":
		r.Currency = "VND"
		return r, nil
	default:
		return receipt{}, errIntegrity
	}
}

func (s service) receipt(w http.ResponseWriter, r *http.Request, user edge.User) {
	key, ok := readKey(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	result, err := readReceipt(ctx, s.pool, user.ID, key, "")
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		edge.Fail(w, http.StatusNotFound, "unresolved")
	case err != nil:
		fail(w, r, err)
	default:
		edge.JSON(w, http.StatusOK, result)
	}
}

// approved returns the version of the PIN that approves a new key, or nil for a
// key that a transfer or a batch already used. That key is answered without a
// PIN. The ledger looks it up again under its locks, so an outdated answer here
// can only cause a refusal. least is the smallest amount that anybody gets. The
// minimum is checked here, before the PIN, so a decided key keeps its receipt
// and a payment that is too small uses up no try.
func (s service) approved(w http.ResponseWriter, r *http.Request, user edge.User, key string, least int64, pin *string) (*int, error) {
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	var decided bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM app.receipts WHERE debit=$1 AND k=$2)
        OR EXISTS (SELECT FROM app.batch_receipts WHERE debit=$1 AND k=$2)`, user.ID, key).Scan(&decided)
	if err != nil || decided {
		return nil, err
	}
	if least < edge.MinTransferVND {
		return nil, errTooSmall
	}
	var digits string
	if pin != nil {
		digits = *pin
	}
	version, err := s.approve(w, r, user.ID, digits)
	return &version, err
}

// decide runs one ledger call in a transaction of its own and settles its commit.
// Transfers and batches share it, so both treat a lost connection alike. call
// makes the decision and reads it back. stored looks up what call returned, on
// another connection, and must refuse a decision that differs from the request.
//
// Never retry an uncertain COMMIT. A durable, matching receipt on a fresh
// checkout can settle it. An absent row cannot establish rollback.
// Locks have one fixed order, so a deadlock points to a fault or to a wallet
// that was unmarked meanwhile. deadlocked reports each one that is repeated.
func decide[T any](parent context.Context, pool *pgxpool.Pool, deadlocked func(),
	call func(context.Context, pgx.Tx) (T, error), stored func(context.Context, T) (T, error)) (T, error) {
	var none T
	ctx, cancel := context.WithTimeout(parent, storeTimeout)
	defer cancel()
	for attempt := 0; ; attempt++ {
		result, err := try(ctx, pool, call)
		if errors.Is(err, errUncertain) || sqlState(err) == "23505" {
			recovery, stop := context.WithTimeout(parent, time.Second)
			defer stop()
			settled, lookupErr := stored(recovery, result)
			if lookupErr != nil {
				return none, errors.Join(errUncertain, err, lookupErr)
			}
			return settled, nil
		}
		// Only confirmed transaction aborts allow another complete attempt.
		if !retryableAbort(err) || attempt >= 2 {
			return result, err
		}
		if sqlState(err) == "40P01" {
			deadlocked()
		}
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(time.Duration(5+rand.IntN(20)) * time.Millisecond):
		}
	}
}

func (s service) send(parent context.Context, p payment, deadlocked func()) (receipt, error) {
	return decide(parent, s.pool, deadlocked,
		func(ctx context.Context, tx pgx.Tx) (receipt, error) { return p.decide(ctx, tx) },
		func(ctx context.Context, result receipt) (receipt, error) {
			stored, err := readReceipt(ctx, s.pool, p.actor, p.key, result.ID)
			if err == nil && (!p.matches(stored) || (result.ID != "" && result != stored)) {
				err = errIntegrity
			}
			return stored, err
		})
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func retryableAbort(err error) bool {
	code := sqlState(err)
	return code == "40001" || code == "40P01"
}

func (p payment) matches(r receipt) bool {
	return r.ActorID == p.actor && r.Key == p.key && r.To == p.to && r.Amount == strconv.FormatInt(p.amount, 10)
}

// The request context may already be cancelled. pgx discards a connection
// whose transaction cannot be rolled back.
func rollback(tx pgx.Tx, err *error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if e := tx.Rollback(ctx); e != nil && !errors.Is(e, pgx.ErrTxClosed) {
		*err = errors.Join(*err, e)
	}
}

func try[T any](ctx context.Context, pool *pgxpool.Pool, call func(context.Context, pgx.Tx) (T, error)) (result T, err error) {
	var none T
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return none, err
	}
	defer conn.Release()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return none, err
	}
	defer rollback(tx, &err)
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='2500ms'`); err != nil {
		return none, err
	}
	if result, err = call(ctx, tx); err != nil {
		return none, err
	}
	if err = tx.Commit(ctx); err != nil {
		if retryableAbort(err) || errors.Is(err, pgx.ErrTxCommitRollback) {
			return none, err
		}
		// Even a server error can leave COMMIT unresolved (08007, 40003).
		// Retire this session before looking up the decision on another one.
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return result, errors.Join(errUncertain, err, conn.Conn().Close(cleanup))
	}
	return result, nil
}

func (p payment) decide(ctx context.Context, tx pgx.Tx) (receipt, error) {
	if err := claim(ctx, tx, p.actor, p.key, []string{p.to}, []int64{p.amount}); err != nil {
		return receipt{}, err
	}
	var outcome string
	var id *string
	err := tx.QueryRow(ctx, `SELECT outcome,decision_id::text FROM app.send($1,$2,$3,$4,$5)`,
		p.actor, p.key, p.to, p.amount, p.pinVersion).Scan(&outcome, &id)
	if err != nil {
		return receipt{}, err
	}
	if outcome == "key_reused" && id == nil {
		return receipt{}, errKeyReused
	}
	if id == nil || *id == "" {
		return receipt{}, errIntegrity
	}

	// Read our own write on this transaction, including a stored denial or replay.
	result, err := readReceipt(ctx, tx, p.actor, p.key, *id)
	if errors.Is(err, pgx.ErrNoRows) {
		return receipt{}, errIntegrity
	}
	if err != nil {
		return receipt{}, err
	}
	if !p.matches(result) || result.Outcome != outcome {
		return receipt{}, errIntegrity
	}
	return result, nil
}
