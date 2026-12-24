// nexxo-fp: f941bf42
package pin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// PIN-02: guesses sent together must not pass the limit.
func TestPIN02ParallelGuesses(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 20)
	for i := range results {
		r := f.transfer("alice", i+1, wrong)
		wg.Go(func() { results[i] = f.call(r) })
	}
	wg.Wait()
	counts := map[string]int{}
	for _, w := range results {
		counts[strings.TrimSpace(w.Body.String())]++
	}
	if counts[`{"error":"pin_incorrect"}`] != 5 || counts[`{"error":"pin_locked"}`] != 15 {
		t.Fatalf("expected 5 compared guesses and 15 refused ones, got %v", counts)
	}
	f.ledger(0, 1000000, 1000000)
}

// PIN-02: a lock survives a restart and ends only with the password.
func TestPIN02Lock(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for range 5 {
		refused(t, f.call(f.transfer("alice", 1, wrong)), 403, "pin_incorrect")
	}
	f.state("alice", "locked", 0)
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_locked")
	refused(t, f.call(f.transfer("alice", 1, "")), 403, "pin_locked")
	f.restart()
	f.state("alice", "locked", 0)
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_locked")
	refused(t, f.call(f.change("alice", "another passphrase", wrong)), 422, "wrong_password")
	f.state("alice", "locked", 0)
	f.ledger(0, 1000000, 1000000)
	// A lock blocks sending only.
	status(t, f.call(f.request("GET", "/v1/wallet", f.users["alice"], "", nil)), 200)

	f.setPIN("alice", wrong)
	f.state("alice", "active", 5)
	refused(t, f.call(f.transfer("alice", 1, right)), 403, "pin_incorrect")
	status(t, f.call(f.transfer("alice", 1, wrong)), 201)
	f.ledger(1, 880000, 1120000)
}

// PIN-02: only wrong tries in a row count.
func TestPIN02CorrectTryStartsOver(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for n := 1; n <= 2; n++ {
		for range 4 {
			refused(t, f.call(f.transfer("alice", n, wrong)), 403, "pin_incorrect")
		}
		f.state("alice", "active", 1)
		// The fifth try is still compared.
		status(t, f.call(f.transfer("alice", n, right)), 201)
		f.state("alice", "active", 5)
	}
	f.ledger(2, 760000, 1240000)
}

// PIN-02: the owner typed the right PIN and lost the connection. That is no guess.
func TestPIN02ClientLeaves(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	for range 5 {
		ctx, leave := context.WithCancel(t.Context())
		f.sql.set("app.reserve_pin_try", leave)
		f.call(f.transfer("alice", 1, right).WithContext(ctx))
		leave()
		if f.sql.count() != 1 {
			t.Fatal("no try was counted before the PIN was compared")
		}
	}
	f.sql.set("", nil)
	f.state("alice", "active", 5)
	f.ledger(0, 1000000, 1000000)
	status(t, f.call(f.transfer("alice", 1, right)), 201)
	f.ledger(1, 880000, 1120000)
}

// PIN-02: setting a PIN needs the password of a live session of the same user.
func TestPIN02SetPIN(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.setPIN("alice", right)
	unchanged := func(label string) {
		t.Helper()
		var version, tries int
		must(t, f.db.QueryRow(t.Context(), "SELECT version, tries FROM app.transfer_pins WHERE user_id=$1", f.users["alice"].id).Scan(&version, &tries))
		if version != 1 || tries != 0 {
			t.Fatalf("%s: expected version 1 without tries, got %d with %d", label, version, tries)
		}
	}
	unchanged("first PIN")
	refused(t, f.call(f.change("alice", "another passphrase", wrong)), 422, "wrong_password")
	unchanged("wrong password")
	for _, weak := range []string{"000000", "777777", "123456", "654321", "012345", "987654", "12345", "1234567", "48291a", ""} {
		refused(t, f.call(f.change("alice", password, weak)), 400, "invalid_request")
	}
	refused(t, f.call(f.request("POST", "/v1/pin", f.users["alice"], "", map[string]string{"pin": wrong})), 400, "invalid_request")
	unchanged("weak or incomplete")
	stale := f.change("binh", password, wrong)
	stale.Header.Set("X-Actor-ID", f.users["alice"].id)
	refused(t, f.call(stale), 403, "forbidden")
	unchanged("another user's session")

	// A change needs the version that the password was checked against.
	f.sql.set("password_phc", func() { f.exec("UPDATE app.users SET auth_version=auth_version+1 WHERE handle='alice'") })
	refused(t, f.call(f.change("alice", password, wrong)), 401, "unauthorized")
	f.sql.set("", nil)
	unchanged("session ended during the change")
	refused(t, f.call(f.request("GET", "/v1/pin", f.users["alice"], "", nil)), 401, "unauthorized")
}

// PIN-02: the old password was right when it was checked, but its replacement
// commits first. A PIN set with the old one must not survive that.
func TestPIN02SetPINDuringPasswordChange(t *testing.T) {
	f := setup(t, "alice", "binh")
	ctx := t.Context()
	change, err := f.db.Begin(ctx)
	must(t, err)
	defer change.Rollback(ctx)
	_, err = change.Exec(ctx, "UPDATE app.users SET auth_version=auth_version+1 WHERE handle='alice'")
	must(t, err)
	answer := make(chan *httptest.ResponseRecorder, 1)
	r := f.change("alice", password, right)
	go func() { answer <- f.call(r) }()
	waitForBlocked(t, change)
	must(t, change.Commit(ctx))
	refused(t, <-answer, 401, "unauthorized")
	var pins int
	must(t, f.db.QueryRow(ctx, "SELECT count(*) FROM app.transfer_pins").Scan(&pins))
	if pins != 0 {
		t.Fatal("a PIN was set with a password that no longer counts")
	}
}

// PIN-02: guesses of the password through this route share the sign-in limit.
func TestPIN02PasswordGuesses(t *testing.T) {
	f := setup(t, "alice", "binh")
	for range 10 {
		refused(t, f.call(f.change("alice", "another passphrase", right)), 422, "wrong_password")
	}
	refused(t, f.call(f.change("alice", password, right)), 429, "rate_limited")
	f.state("alice", "none", 5)
}

// Asking for the state is something the page does by itself. It is not use.
func TestPIN02StateDoesNotExtendSession(t *testing.T) {
	f := setup(t, "alice", "binh")
	f.exec("UPDATE app.sessions SET last_seen_at=clock_timestamp()-interval '10 minutes'")
	idle := func() (minutes int) {
		must(t, f.db.QueryRow(t.Context(), `SELECT extract(epoch FROM clock_timestamp()-last_seen_at)::int/60
            FROM app.sessions WHERE user_id=$1`, f.users["alice"].id).Scan(&minutes))
		return minutes
	}
	f.state("alice", "none", 5)
	if idle() != 10 {
		t.Fatal("asking for the PIN state extended the session")
	}
	f.setPIN("alice", right)
	if idle() != 0 {
		t.Fatal("setting a PIN did not count as use")
	}
}

func records(t *testing.T, logs *bytes.Buffer) (all []map[string]any) {
	t.Helper()
	for line := range strings.Lines(logs.String()) {
		var record map[string]any
		must(t, json.Unmarshal([]byte(line), &record))
		all = append(all, record)
	}
	return all
}

func causes(t *testing.T, logs *bytes.Buffer) (all []string) {
	t.Helper()
	for _, record := range records(t, logs) {
		all = append(all, record["outcome"].(string))
	}
	return all
}

// PIN-02: every refusal can be found by its request ID, and no secret is logged.
func TestPIN02Logs(t *testing.T) {
	f := setup(t, "alice", "binh")
	logs := capture(t)
	var ids []string
	call := func(r *http.Request) {
		ids = append(ids, f.call(r).Header().Get("X-Request-ID"))
	}
	call(f.transfer("alice", 1, right))
	f.setPIN("alice", right)
	logs.Reset()
	ids = nil
	call(f.transfer("alice", 1, ""))
	for range 6 {
		call(f.transfer("alice", 1, wrong))
	}
	call(f.change("alice", "another passphrase", right))
	stale := f.change("binh", password, right)
	stale.Header.Set("X-Actor-ID", f.users["alice"].id)
	call(stale)

	want := []string{"pin_required", "pin_incorrect", "pin_incorrect", "pin_incorrect", "pin_incorrect", "pin_incorrect", "pin_locked", "wrong_password", "actor_mismatch"}
	if got := causes(t, logs); !slices.Equal(got, want) {
		t.Fatalf("expected causes %v, got %v", want, got)
	}
	for i, record := range records(t, logs) {
		route := "/v1/transfers"
		if i >= 7 {
			route = "/v1/pin"
		}
		if record["request_id"] != ids[i] || ids[i] == "" || record["route"] != route {
			t.Fatalf("record %d does not belong to its request on %s: %v", i, route, record)
		}
	}
	var phc string
	must(t, f.db.QueryRow(t.Context(), "SELECT pin_phc FROM app.transfer_pins").Scan(&phc))
	for _, secret := range []string{right, wrong, phc, "argon2", password, "another passphrase", "alice", f.users["alice"].id, key(1)} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("a secret or an identity appears in the log")
		}
	}
	if !strings.HasPrefix(phc, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal("the PIN is not stored as an Argon2id hash")
	}
}
