// nexxo-fp: eaea5e73
package pin_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// These cases come from the expectations of the independent review.

// The PIN is asked before the wallet decides, so a refusal reveals nothing and
// stores no denial.
func TestPIN01BeforeDenials(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for n, to := range map[int]string{1: "alice", 2: "nobody", 3: "binh"} {
		send := func(pin string) (int, map[string]string) {
			body := map[string]string{"to": to, "amount": "1000000", "pin": pin}
			if pin == "" {
				delete(body, "pin")
			}
			return n, body
		}
		n, body := send("")
		refused(t, f.call(f.request("POST", "/v1/transfers", f.users["alice"], key(n), body)), 403, "pin_required")
		_, body = send(wrong)
		refused(t, f.call(f.request("POST", "/v1/transfers", f.users["alice"], key(n), body)), 403, "pin_incorrect")
	}
	f.ledger(0, 1000000, 1000000)
}

// A stored denial is answered like a stored transfer, also while locked.
func TestPIN01ReplayDenial(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	send := func(pin string) string {
		body := map[string]string{"to": "nobody", "amount": "10000"}
		if pin != "" {
			body["pin"] = pin
		}
		w := f.call(f.request("POST", "/v1/transfers", f.users["alice"], key(1), body))
		status(t, w, 422)
		return w.Body.String()
	}
	first := send(right)
	for range 5 {
		refused(t, f.call(f.transfer("alice", 2, wrong)), 403, "pin_incorrect")
	}
	if send("") != first || send(wrong) != first {
		t.Fatal("a stored denial changed")
	}
	f.state("alice", "locked", 0)
	f.ledger(1, 1000000, 1000000)
}

// Leaving costs the owner nothing after a right PIN. After a wrong one the try
// still counts, or closing the connection would buy free guesses.
func TestPIN02ClientLeavesAfterWrongPIN(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for range 5 {
		ctx, leave := context.WithCancel(t.Context())
		f.sql.set("app.reserve_pin_try", leave)
		f.call(f.transfer("alice", 1, wrong).WithContext(ctx))
		leave()
	}
	f.sql.set("", nil)
	f.state("alice", "locked", 0)
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_locked")
	f.ledger(0, 1000000, 1000000)
}

// Only a new PIN ends a lock. A new password and a new session do not.
func TestPIN02PasswordChangeKeepsLock(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for range 5 {
		refused(t, f.call(f.transfer("alice", 1, wrong)), 403, "pin_incorrect")
	}
	const next = "another fixture passphrase"
	w := f.call(f.request("POST", "/v1/password", f.users["alice"], "", map[string]string{"current": password, "password": next}))
	status(t, w, 204)
	f.users["alice"].cookie = w.Result().Cookies()[0]
	f.state("alice", "locked", 0)
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_locked")
	status(t, f.call(f.change("alice", next, right)), 204)
	status(t, f.call(f.transfer("alice", 1, right)), 201)
	f.ledger(1, 880000, 1120000)
}

type tries struct {
	t *testing.T
	f *fixture
	c *pgx.Conn
}

func (s tries) reserve() (number int) {
	s.t.Helper()
	must(s.t, s.c.QueryRow(s.t.Context(), "SELECT tries FROM app.reserve_pin_try($1)", s.f.users["alice"].id).Scan(&number))
	return number
}

func (s tries) clear(number int) {
	s.t.Helper()
	_, err := s.c.Exec(s.t.Context(), "SELECT app.clear_pin_tries($1,1,$2)", s.f.users["alice"].id, number)
	must(s.t, err)
}

// A right PIN settles its own try and every earlier one, never a later one.
func TestPIN02OverlappingTries(t *testing.T) {
	f := setup(t, "alice")
	f.setPIN("alice", right)
	s := tries{t, f, f.app()}
	first, second := s.reserve(), s.reserve()
	s.clear(first)
	f.state("alice", "active", 4)
	s.clear(second)
	f.state("alice", "active", 5)

	// The later of two right PINs finishes first. Then comes a wrong one.
	slow, fast := s.reserve(), s.reserve()
	s.clear(fast)
	s.reserve()
	s.clear(slow)
	f.state("alice", "active", 4)
}

// Right PINs sent together must not lock their owner out. The hashing slots
// bound how many tries are open at once.
func TestPIN02ParallelCorrectTries(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	f.exec("ALTER TABLE app.transfer_pins ADD CONSTRAINT open_tries CHECK (tries <= 2)")
	var wg sync.WaitGroup
	results := make([]int, 12)
	for i := range results {
		r := f.transfer("alice", i+1, right)
		wg.Go(func() { results[i] = f.call(r).Code })
	}
	wg.Wait()
	counts := map[int]int{}
	for _, code := range results {
		counts[code]++
	}
	if counts[201] != 8 || counts[422] != 4 {
		t.Fatalf("expected 8 transfers and 4 denials for lack of funds, got %v", counts)
	}
	f.state("alice", "active", 5)
	f.ledger(12, 40000, 1960000)
}

// A busy server answers 429 without using up a try. A decided key needs no slot.
func TestPIN02Busy(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	status(t, f.call(f.transfer("alice", 1, right)), 201)
	held, gate := make(chan struct{}, 2), make(chan struct{})
	var reserved atomic.Int32
	f.sql.set("app.reserve_pin_try", func() {
		// Hold the first two, which then keep both slots.
		if reserved.Add(1) <= 2 {
			held <- struct{}{}
			<-gate
		}
	})
	var wg sync.WaitGroup
	release := sync.OnceFunc(func() { close(gate); wg.Wait() })
	// Also after a failed check, which would otherwise hang.
	t.Cleanup(release)
	for n := 2; n <= 3; n++ {
		r := f.transfer("alice", n, right)
		wg.Go(func() {
			if w := f.call(r); w.Code != 201 {
				t.Errorf("expected HTTP 201, got %d %s", w.Code, w.Body)
			}
		})
	}
	<-held
	<-held
	f.state("alice", "active", 3)
	logs := capture(t)
	w := f.call(f.transfer("alice", 4, right))
	refused(t, w, 429, "rate_limited")
	if w.Header().Get("Retry-After") != "1" || !slices.Equal(causes(t, logs), []string{"busy"}) {
		t.Fatal("expected a busy answer that asks for one second")
	}
	// A client that leaves the queue costs nothing either.
	ctx, leave := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer leave()
	status(t, f.call(f.transfer("alice", 5, right).WithContext(ctx)), 503)
	f.state("alice", "active", 3)
	status(t, f.call(f.transfer("alice", 1, "")), 201)
	// Nobody who hashes holds a wallet or keeps reads waiting.
	status(t, f.call(f.request("GET", "/v1/wallet", f.users["alice"], "", nil)), 200)
	f.ledger(1, 880000, 1120000)
	release()
	f.state("alice", "active", 5)
	f.ledger(3, 640000, 1360000)
}
