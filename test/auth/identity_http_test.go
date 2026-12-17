// nexxo-fp: e5d95a3d
package auth_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

// Exercise both handlers independently of the identity serializer test.
// The isolated database models only the columns needed by these routes.
func TestIdentityHTTP(t *testing.T) {
	if os.Getenv("AUTH_ISOLATED_PG") != "1" {
		t.Skip("run sh test/auth/postgres.sh for isolated PostgreSQL")
	}
	ctx := t.Context()
	const socket = "host=/tmp user=postgres sslmode=disable "
	admin, err := pgxpool.New(ctx, socket+"dbname=postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, "CREATE DATABASE identity_http"); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, socket+"dbname=identity_http")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(ctx, `CREATE SCHEMA app;
		CREATE TABLE app.users(id uuid, handle text, password_phc text);
		CREATE TABLE app.sessions(token_digest bytea, user_id uuid,
			expires_at timestamptz DEFAULT clock_timestamp() + interval '12 hours')`)
	if err != nil {
		t.Fatal(err)
	}

	const passphrase = "sample identity fixture"
	salt := make([]byte, 16)
	hash := argon2.IDKey([]byte(passphrase), salt, 2, 19*1024, 1, 32)
	phc := "$argon2id$v=19$m=19456,t=2,p=1$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(hash)
	if _, err := db.Exec(ctx, "INSERT INTO app.users VALUES ($1,'alice',$2),($3,'bob',$2)", userID, phc, otherID); err != nil {
		t.Fatal("could not seed identity fixture")
	}

	const origin = "http://localhost:8081"
	mux := http.NewServeMux()
	auth.New(db, false).Register(mux)
	handler := edge.Middleware(origin, mux)
	for _, account := range []struct{ id, handle string }{{userID, "alice"}, {otherID, "bob"}} {
		t.Run(account.handle, func(t *testing.T) {
			want := map[string]any{"user": map[string]any{"id": account.id, "handle": account.handle}}
			check := func(r *http.Request) *httptest.ResponseRecorder {
				t.Helper()
				r.Header.Set("Origin", origin)
				r.Header.Set("X-Wallet-Request", "1")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: expected 200, got %d", r.URL.Path, w.Code)
				}
				var got any
				if json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: identity JSON must contain exactly the signed-in user's id and handle", r.URL.Path)
				}
				return w
			}
			body, _ := json.Marshal(map[string]string{"handle": account.handle, "password": passphrase})
			login := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/login", bytes.NewReader(body))
			login.Header.Set("Content-Type", "application/json")
			cookies := check(login).Result().Cookies()
			if len(cookies) != 1 {
				t.Fatal("expected one session cookie")
			}
			me := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/me", nil)
			me.AddCookie(cookies[0])
			check(me)
		})
	}
}
