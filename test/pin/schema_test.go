// nexxo-fp: aaaf361d
package pin_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// app connects as the runtime role, without the application in between.
func (f *fixture) app() *pgx.Conn {
	f.t.Helper()
	c, err := pgx.Connect(f.t.Context(), "host=/tmp sslmode=disable user=wallet_app dbname="+f.name)
	must(f.t, err)
	f.t.Cleanup(func() { c.Close(f.t.Context()) })
	return c
}

func state(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// PIN-01: the database refuses a new transfer without the current version, even
// if the application forgets to ask.
func TestPIN01Schema(t *testing.T) {
	f := setup(t, "alice", "binh", "chi")
	f.setPIN("alice", right)
	c := f.app()
	alice, chi := f.users["alice"].id, f.users["chi"].id
	send := func(from string, n int, version any) (outcome string, err error) {
		var id *string
		err = c.QueryRow(t.Context(), "SELECT outcome,decision_id::text FROM app.send($1,$2,'binh',120000,$3::integer)", from, key(n), version).Scan(&outcome, &id)
		return outcome, err
	}
	refuse := func(label string, err error) {
		t.Helper()
		if state(err) != "PN001" {
			t.Fatalf("%s: expected PN001, got %v", label, err)
		}
	}
	for _, version := range []any{nil, 0, 2, -1} {
		_, err := send(alice, 1, version)
		refuse("version that is not current", err)
	}
	for _, version := range []any{nil, 0, 1} {
		_, err := send(chi, 1, version)
		refuse("user without a PIN", err)
	}
	f.ledger(0, 1000000, 1000000)
	if outcome, err := send(alice, 1, 1); err != nil || outcome != "posted" {
		t.Fatalf("current version: expected posted, got %q, %v", outcome, err)
	}
	// The key is looked up before the PIN.
	if outcome, err := send(alice, 1, nil); err != nil || outcome != "posted" {
		t.Fatalf("decided key without a PIN: expected posted, got %q, %v", outcome, err)
	}
	f.ledger(1, 880000, 1120000)

	// The previous image calls the function without a version. It must never
	// skip a PIN, and its other users keep working.
	old := func(from string, n int) (outcome string, err error) {
		var id *string
		err = c.QueryRow(t.Context(), "SELECT outcome,decision_id::text FROM app.send($1,$2,'binh',120000)", from, key(n)).Scan(&outcome, &id)
		return outcome, err
	}
	_, err := old(alice, 2)
	refuse("previous image, user with a PIN", err)
	if outcome, err := old(alice, 1); err != nil || outcome != "posted" {
		t.Fatalf("previous image, decided key: expected posted, got %q, %v", outcome, err)
	}
	if outcome, err := old(chi, 1); err != nil || outcome != "posted" {
		t.Fatalf("previous image, user without a PIN: expected posted, got %q, %v", outcome, err)
	}
	f.ledger(2, 880000, 1240000)
}

// The new function keeps the spending rule of the old one.
func TestPIN01ParallelSpending(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	alice := f.users["alice"].id
	var wg sync.WaitGroup
	outcomes := make([]string, 8)
	errs := make([]error, 8)
	for i := range outcomes {
		c := f.app()
		wg.Go(func() {
			errs[i] = c.QueryRow(t.Context(), "SELECT outcome FROM app.send($1,$2,'binh',300000,1)", alice, key(i+1)).Scan(&outcomes[i])
		})
	}
	wg.Wait()
	counts := map[string]int{}
	for i, outcome := range outcomes {
		must(t, errs[i])
		counts[outcome]++
	}
	if counts["posted"] != 3 || counts["insufficient_funds"] != 5 {
		t.Fatalf("expected 3 posted and 5 refused for lack of funds, got %v", counts)
	}
	f.ledger(8, 100000, 1900000)
}

// PIN-02: a correct try clears the count only if no later try was reserved.
// Otherwise a slow one would reopen a PIN that wrong guesses locked meanwhile.
func TestPIN02SlowCorrectTry(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	c := f.app()
	alice := f.users["alice"].id
	reserve := func() (version, number int, err error) {
		var phc string
		err = c.QueryRow(t.Context(), "SELECT pin_phc, version, tries FROM app.reserve_pin_try($1)", alice).Scan(&phc, &version, &number)
		return version, number, err
	}
	clear := func(version, number int) {
		_, err := c.Exec(t.Context(), "SELECT app.clear_pin_tries($1,$2,$3)", alice, version, number)
		must(t, err)
	}
	version, slow, err := reserve()
	must(t, err)
	for want := 2; want <= 5; want++ {
		if _, number, err := reserve(); err != nil || number != want {
			t.Fatalf("expected try %d, got %d, %v", want, number, err)
		}
	}
	if _, _, err := reserve(); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a sixth try was reserved: %v", err)
	}
	clear(version, slow)
	f.state("alice", "locked", 0)

	f.setPIN("alice", right)
	clear(version, 0)
	next, number, err := reserve()
	must(t, err)
	if next != version+1 || number != 1 {
		t.Fatalf("a new PIN needs a new version and no tries, got %d and %d", next, number)
	}
	clear(version, number)
	f.state("alice", "active", 4)
	clear(next, number)
	f.state("alice", "active", 5)
}

// The runtime can change a PIN only through the three functions.
func TestPIN02Privileges(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	c := f.app()
	for _, sql := range []string{
		"UPDATE app.transfer_pins SET tries=0", "DELETE FROM app.transfer_pins", "TRUNCATE app.transfer_pins",
		"INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) SELECT id,'x',1,0 FROM app.users WHERE handle='binh'",
	} {
		if _, err := c.Exec(t.Context(), sql); state(err) != "42501" {
			t.Fatalf("%s: expected insufficient privilege, got %v", sql, err)
		}
	}
	// Without the digest of a live session of the right version nothing changes.
	var changed bool
	must(t, c.QueryRow(t.Context(), "SELECT app.set_pin($1,1,'x')", []byte("not a session")).Scan(&changed))
	if changed {
		t.Fatal("a PIN was set without a session")
	}
	f.state("binh", "none", 5)
}
