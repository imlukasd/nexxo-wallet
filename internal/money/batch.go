// nexxo-fp: 369ebf53
package money

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"nexxo.local/wallet/internal/edge"
)

const (
	maxLines = 20
	maxTotal = 1_000_000 // one PIN approves no more than it does for a transfer
	// Every line of an approved batch tells whether a handle exists.
	linesPerMinute = 60
)

type batchLine struct {
	to     string
	amount int64
}

// batch pays all of its lines or none.
type batch struct {
	actor, key string
	lines      []batchLine
	pinVersion *int // the PIN that approved it, or nil for a decided key
}

// storedLine has an ID once it was paid and a problem if it never can be.
type storedLine struct {
	batchLine
	id, problem string
}

type storedBatch struct {
	id, outcome string
	total       int64
	lines       []storedLine
}

type paidLine struct {
	ID     string `json:"id"`
	To     string `json:"to"`
	Amount string `json:"amount"`
}

type refusedLine struct {
	To      string  `json:"to"`
	Amount  string  `json:"amount"`
	Problem *string `json:"problem"`
}

type batchReceipt struct {
	ID       string `json:"id"`
	ActorID  string `json:"actorId"`
	Key      string `json:"key"`
	Outcome  string `json:"outcome"`
	Total    string `json:"total"`
	Currency string `json:"currency"`
	Lines    any    `json:"lines"` // paidLine or refusedLine
}

func (b storedBatch) receipt(actor, key string) batchReceipt {
	paid, refused := []paidLine{}, []refusedLine{}
	for _, l := range b.lines {
		amount := strconv.FormatInt(l.amount, 10)
		if b.outcome == "posted" {
			paid = append(paid, paidLine{l.id, l.to, amount})
			continue
		}
		line := refusedLine{To: l.to, Amount: amount}
		if l.problem != "" {
			line.Problem = &l.problem
		}
		refused = append(refused, line)
	}
	r := batchReceipt{b.id, actor, key, b.outcome, strconv.FormatInt(b.total, 10), "VND", refused}
	if b.outcome == "posted" {
		r.Lines = paid
	}
	return r
}

// readBatch returns pgx.ErrNoRows if this actor has no batch with this key.
func readBatch(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, actor, key string) (storedBatch, error) {
	var b storedBatch
	rows, err := db.Query(ctx, `
        SELECT id::text, outcome, total, target, amount, COALESCE(decision_id::text,''), COALESCE(problem,'')
        FROM app.batch_receipts WHERE debit=$1 AND k=$2 ORDER BY line`, actor, key)
	if err != nil {
		return b, err
	}
	b.lines, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (l storedLine, err error) {
		err = row.Scan(&b.id, &b.outcome, &b.total, &l.to, &l.amount, &l.id, &l.problem)
		return l, err
	})
	if err != nil {
		return storedBatch{}, err
	}
	if len(b.lines) == 0 {
		return storedBatch{}, pgx.ErrNoRows
	}
	if !b.consistent() {
		return storedBatch{}, errIntegrity
	}
	return b, nil
}

// consistent refuses to show half a batch as a result.
func (b storedBatch) consistent() bool {
	var sum int64
	paid, bad := 0, 0
	for _, l := range b.lines {
		sum += l.amount
		if l.id != "" {
			paid++
		}
		if l.problem != "" {
			bad++
		}
	}
	if sum != b.total {
		return false
	}
	switch b.outcome {
	case "posted":
		return paid == len(b.lines) && bad == 0
	case "insufficient_funds":
		return paid == 0 && bad == 0
	case "line_refused":
		return paid == 0 && bad > 0
	}
	return false
}

func (b batch) matches(s storedBatch) bool {
	return slices.EqualFunc(b.lines, s.lines, func(l batchLine, stored storedLine) bool { return l == stored.batchLine })
}

func (b batch) decide(ctx context.Context, tx pgx.Tx) (storedBatch, error) {
	targets, amounts := make([]string, len(b.lines)), make([]int64, len(b.lines))
	for i, l := range b.lines {
		targets[i], amounts[i] = l.to, l.amount
	}
	if err := claim(ctx, tx, b.actor, b.key, targets, amounts); err != nil {
		return storedBatch{}, err
	}
	var outcome string
	var id *string
	err := tx.QueryRow(ctx, `SELECT outcome,batch_id::text FROM app.send_batch($1,$2,$3,$4,$5)`,
		b.actor, b.key, targets, amounts, b.pinVersion).Scan(&outcome, &id)
	if err != nil {
		return storedBatch{}, err
	}
	if outcome == "key_reused" && id == nil {
		return storedBatch{}, errKeyReused
	}
	// Read our own write on this transaction, including a stored denial or replay.
	result, err := readBatch(ctx, tx, b.actor, b.key)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedBatch{}, errIntegrity
	}
	if err != nil {
		return storedBatch{}, err
	}
	if id == nil || result.id != *id || result.outcome != outcome || !b.matches(result) {
		return storedBatch{}, errIntegrity
	}
	return result, nil
}

func (s service) sendBatch(parent context.Context, b batch, deadlocked func()) (storedBatch, error) {
	return decide(parent, s.pool, deadlocked,
		func(ctx context.Context, tx pgx.Tx) (storedBatch, error) { return b.decide(ctx, tx) },
		func(ctx context.Context, result storedBatch) (storedBatch, error) {
			stored, err := readBatch(ctx, s.pool, b.actor, b.key)
			switch {
			case err != nil:
			case result.id != "" && result.id != stored.id:
				// Ours was lost and a repeat of the key decided first. The ledger
				// is healthy, so this stays uncertain, as for a transfer.
				err = pgx.ErrNoRows
			case !b.matches(stored) || (result.id != "" &&
				(result.outcome != stored.outcome || !slices.Equal(result.lines, stored.lines))):
				err = errIntegrity
			}
			return stored, err
		})
}

func (s service) batch(w http.ResponseWriter, r *http.Request, user edge.User) {
	key, ok := readKey(w, r)
	if !ok {
		return
	}
	var body struct {
		Lines []struct {
			To     string `json:"to"`
			Amount string `json:"amount"`
		} `json:"lines"`
		PIN *string `json:"pin"`
	}
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	b := batch{actor: user.ID, key: key}
	valid := len(body.Lines) >= 2 && len(body.Lines) <= maxLines && (body.PIN == nil || pinDigits.MatchString(*body.PIN))
	seen := map[string]bool{}
	var total int64
	least := int64(maxTotal)
	for _, l := range body.Lines {
		// The pattern allows at most 1000000, so this cannot fail or overflow.
		amount, err := strconv.ParseInt(l.Amount, 10, 64)
		valid = valid && err == nil && amountVND.MatchString(l.Amount) && handle.MatchString(l.To) && !seen[l.To]
		if !valid {
			break
		}
		seen[l.To] = true
		total += amount
		least = min(least, amount)
		b.lines = append(b.lines, batchLine{l.To, amount})
	}
	if !valid || total > maxTotal {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	var err error
	if b.pinVersion, err = s.approved(w, r, user, key, least, body.PIN); err != nil {
		fail(w, r, err)
		return
	}
	// After the PIN: a refused one learns nothing. A decided key learns nothing new.
	if b.pinVersion != nil && !s.lines(w, r, user, len(b.lines)) {
		return
	}
	result, err := s.sendBatch(r.Context(), b, func() { edge.Note(w, r, "deadlock_retried") })
	switch {
	case errors.Is(err, errKeyReused):
		edge.Fail(w, http.StatusConflict, "key_reused")
	case err != nil:
		fail(w, r, err)
	case result.outcome == "posted":
		edge.JSON(w, http.StatusCreated, result.receipt(user.ID, key))
	default:
		edge.JSON(w, http.StatusUnprocessableEntity, result.receipt(user.ID, key))
	}
}

func (s service) batchReceipt(w http.ResponseWriter, r *http.Request, user edge.User) {
	key, ok := readKey(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeTimeout)
	defer cancel()
	result, err := readBatch(ctx, s.pool, user.ID, key)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		edge.Fail(w, http.StatusNotFound, "unresolved")
	case err != nil:
		fail(w, r, err)
	default:
		edge.JSON(w, http.StatusOK, result.receipt(user.ID, key))
	}
}
