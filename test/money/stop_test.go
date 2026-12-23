// nexxo-fp: 5308d1bd
package money_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// STOP-02: the runtime can stop writes for every process and cannot reopen them.
func testWriteStop(t *testing.T, admin *pgx.Conn) {
	f := newFixture(t, admin, "stopped")
	check(t, f.observer, "the runtime may stop writes", `SELECT to_regprocedure('app.stop_writes(text)') IS NOT NULL`)
	sent := commitSend(t, f.app, expectedSend{"", alice, key, "bob", bob, "posted", 120000})

	// A send already waits for a wallet when the stop commits. It must see it.
	holder, stopper := connect(t, f.db, "wallet_migrator"), connect(t, f.db, "wallet_app")
	run(t, holder, "SET ROLE wallet_owner")
	run(t, holder, "BEGIN")
	run(t, holder, probeWallet, bob)
	run(t, f.app, beginSend)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := callSend(ctx, f.app, expectedSend{"", alice, k2, "bob", bob, "posted", 1})
		done <- err
	}()
	waitBlocked(t, f.observer, holder, done)
	run(t, stopper, "SELECT app.stop_writes('integrity')")
	run(t, stopper, "SELECT app.stop_writes('integrity')")
	run(t, holder, "ROLLBACK")
	state(t, <-done, "WS001")
	run(t, f.app, "ROLLBACK")
	check(t, f.observer, "one open stop", `SELECT count(*)=1 FROM app.write_stops WHERE cleared_at IS NULL`)

	// A new send, a replay, a denial and a signup all wait for the owner.
	for _, s := range []expectedSend{
		{"", alice, k3, "bob", bob, "", 1}, sent, {"", alice, k3, "nobody", "", "", 1},
	} {
		_, err := callSend(t.Context(), f.app, s)
		state(t, err, "WS001")
	}
	_, err := f.app.Exec(t.Context(), `INSERT INTO app.users(handle,password_phc) VALUES('dora','fixture')`)
	state(t, err, "WS001")
	observe(t, f, []expectedSend{sent}, 880000, 1120000, 1000000)
	check(t, f.app, "receipts stay readable", `SELECT count(*)=1 FROM app.receipts WHERE id=$1`, sent.ID)

	for _, sql := range []string{
		"UPDATE app.write_stops SET cleared_at=now()", "DELETE FROM app.write_stops", "TRUNCATE app.write_stops",
		"INSERT INTO app.write_stops(reason) VALUES('integrity')",
	} {
		_, err := f.app.Exec(t.Context(), sql)
		state(t, err, "42501")
	}
	_, err = f.app.Exec(t.Context(), "SELECT app.stop_writes('secret detail')")
	state(t, err, "23514")

	run(t, holder, "UPDATE app.write_stops SET cleared_at=now() WHERE cleared_at IS NULL")
	commitSend(t, f.app, sent)
	next := commitSend(t, f.app, expectedSend{"", alice, k2, "bob", bob, "posted", 1})
	observe(t, f, []expectedSend{sent, next}, 879999, 1120001, 1000000)
}
