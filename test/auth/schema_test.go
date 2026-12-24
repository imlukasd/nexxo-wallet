// nexxo-fp: 42fb4503
package auth_test

import (
	"os"
	"strings"
	"testing"
)

// authSchema returns the real auth migrations for a database that has only a
// stand-in for app.users. It needs the wallet_app role.
func authSchema(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for _, name := range []string{"db/003_auth.sql", "db/007_sessions.sql", "db/009_transfer_pins.sql"} {
		migration, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		up, _, ok := strings.Cut(string(migration), "-- +goose Down")
		if !ok || !strings.Contains(up, "-- +goose Up") {
			t.Fatal("missing Goose markers")
		}
		all.WriteString(up)
	}
	return all.String()
}

const standIn = `DO $$ BEGIN
        IF to_regrole('wallet_app') IS NULL THEN CREATE ROLE wallet_app LOGIN; END IF;
    END $$;
    CREATE SCHEMA app;
    CREATE TABLE app.users(id uuid PRIMARY KEY, handle text, password_phc text);
`
