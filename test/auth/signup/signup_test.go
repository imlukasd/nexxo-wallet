// nexxo-fp: b04a6a68
package signup_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func (f fixture) identity(t *testing.T, w *httptest.ResponseRecorder, code int, handle string) string {
	t.Helper()
	status(t, w, code)
	var id string
	if err := f.observe.QueryRow(t.Context(), "SELECT id::text FROM app.users WHERE handle=$1", handle).Scan(&id); err != nil {
		t.Fatalf("missing committed identity: %v", err)
	}
	want := map[string]any{"user": map[string]any{"id": id, "handle": handle}}
	var got any
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("expected exact committed identity")
	}
	return id
}

func (f fixture) issued(t *testing.T, w *httptest.ResponseRecorder, code int, handle string) *http.Cookie {
	t.Helper()
	id := f.identity(t, w, code, handle)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || len(w.Result().Header.Values("Set-Cookie")) != 1 {
		t.Fatal("expected one session cookie")
	}
	c := cookies[0]
	if c.Name != "wallet_dev" || c.Path != "/" || c.Domain != "" || !c.HttpOnly || c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 43200 {
		t.Fatal("invalid local session attributes")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(c.Value)
	if err != nil || len(raw) != 32 {
		t.Fatal("invalid session token")
	}
	digest := sha256.Sum256(raw)
	f.check(t, "matching fresh session", `SELECT count(*)=1 FROM app.sessions
        WHERE token_digest=$1 AND user_id=$2 AND expires_at BETWEEN clock_timestamp()+interval '11 hours 59 minutes'
        AND clock_timestamp()+interval '12 hours'`, digest[:], id)
	f.check(t, "one posted opening credit to the new owner", `SELECT count(*)=1
        FROM app.accounts a JOIN app.decisions d ON d.credit=a.id
        WHERE a.owner_id=$1 AND a.id=$1 AND d.kind='seed' AND d.outcome='posted'
        AND d.debit='00000000-0000-0000-0000-000000000000' AND d.amount=1000000
        AND (SELECT sum(CASE WHEN side='credit' THEN amount ELSE -amount END)
             FROM app.postings WHERE account_id=a.id)=1000000`, id)
	f.identity(t, f.call(request(t.Context(), "me", "", "", c)), 200, handle)
	return c
}

func TestSignup(t *testing.T) {
	f := setup(t, "signup_ok")
	ctx := t.Context()
	w := f.call(request(ctx, "signup", "alice", strings.Repeat("e\u0301", 15)))
	c := f.issued(t, w, 201, "alice")
	f.counts(t, 1, 1)
	f.check(t, "password stored as Argon2id", `SELECT password_phc LIKE '$argon2id$%' FROM app.users WHERE handle='alice'`)
	status(t, f.call(request(ctx, "signup", "alice", phrase)), 409)
	f.counts(t, 1, 1)
	f.issued(t, f.call(request(ctx, "login", "alice", strings.Repeat("\u00e9", 15), c)), 200, "alice")
	status(t, f.call(request(ctx, "me", "", "", c)), 401)
	f.counts(t, 1, 1)
}

func TestSignupRotation(t *testing.T) {
	f := setup(t, "signup_rotate")
	ctx := t.Context()
	old := f.issued(t, f.call(request(ctx, "signup", "alice", phrase)), 201, "alice")
	f.issued(t, f.call(request(ctx, "signup", "bob", phrase, old)), 201, "bob")
	status(t, f.call(request(ctx, "me", "", "", old)), 401)
	f.counts(t, 2, 1)
}

func TestSignupInvalid(t *testing.T) {
	f := setup(t, "signup_invalid")
	ctx := t.Context()
	for _, pair := range [][2]string{{"Alice", phrase}, {"ab", phrase}, {"alice", strings.Repeat("e\u0301", 14)}, {"alice", strings.Repeat("a", 129)}} {
		status(t, f.call(request(ctx, "signup", pair[0], pair[1])), 400)
	}
	token := func(b byte) *http.Cookie {
		raw := [32]byte{b}
		return &http.Cookie{Name: "wallet_dev", Value: base64.RawURLEncoding.EncodeToString(raw[:])}
	}
	status(t, f.call(request(ctx, "signup", "alice", phrase, token(1), token(2))), 400)
	f.counts(t, 0, 0)
}

func TestSignupLimit(t *testing.T) {
	f := setup(t, "signup_limit")
	for i := 0; i < 10; i++ {
		status(t, f.call(request(t.Context(), "signup", "demo"+strconv.Itoa(i), phrase)), 201)
	}
	w := f.call(request(t.Context(), "signup", "extra", phrase))
	status(t, w, 429)
	if n, err := strconv.Atoi(w.Result().Header.Get("Retry-After")); err != nil || n < 1 {
		t.Fatal("expected positive Retry-After")
	}
	f.counts(t, 10, 10)
}
