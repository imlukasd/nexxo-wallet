// nexxo-fp: ea95c32f
package signup_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"nexxo.local/wallet/internal/auth"
	"nexxo.local/wallet/internal/edge"
)

const nextPhrase = "a different fixture passphrase"

// device is one signed-in browser of a user.
type device struct {
	f      fixture
	cookie *http.Cookie
	id     string
}

// sessions adds one protected route, because only those keep a session alive.
func sessions(t *testing.T, name string) fixture {
	t.Helper()
	f := setup(t, name)
	mux := http.NewServeMux()
	s := auth.New(f.app, false)
	s.Register(mux)
	mux.HandleFunc("GET /v1/wallet", edge.NewGuard(s.Resolve)(func(w http.ResponseWriter, _ *http.Request, u edge.User) {
		edge.JSON(w, 200, u)
	}))
	f.handler = edge.Middleware(origin, mux)
	return f
}

func (f fixture) device(t *testing.T, route, password string) device {
	t.Helper()
	want := 200
	if route == "signup" {
		want = 201
	}
	w := f.call(request(t.Context(), route, "alice", password))
	status(t, w, want)
	var body struct{ User edge.User }
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || len(w.Result().Cookies()) != 1 {
		t.Fatal("expected an identity and one cookie")
	}
	return device{f, w.Result().Cookies()[0], body.User.ID}
}

func (d device) send(t *testing.T, method, path string, body map[string]string, remote ...string) *httptest.ResponseRecorder {
	t.Helper()
	text := ""
	if body != nil {
		data, _ := json.Marshal(body)
		text = string(data)
	}
	r := httptest.NewRequestWithContext(t.Context(), method, "/v1/"+path, strings.NewReader(text))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Wallet-Request", "1")
	r.Header.Set("X-Actor-ID", d.id)
	if d.cookie != nil {
		r.AddCookie(d.cookie)
	}
	if len(remote) == 1 {
		r.RemoteAddr = remote[0]
	}
	return d.f.call(r)
}

func (d device) alive(t *testing.T, label string, want int) {
	t.Helper()
	if w := d.send(t, "GET", "me", nil); w.Code != want {
		t.Fatalf("%s: session answers %d, want %d", label, w.Code, want)
	}
}

func change(current, next string) map[string]string {
	return map[string]string{"current": current, "password": next}
}

// AUTH-04: fifteen minutes without a wallet request end a session. Asking who
// is signed in does not count, or an open page would keep itself alive.
func TestIdleSession(t *testing.T) {
	f := sessions(t, "idle")
	d := f.device(t, "signup", phrase)
	idle := func(seconds int) {
		t.Helper()
		f.exec(t, fmt.Sprintf("UPDATE app.sessions SET last_seen_at=clock_timestamp()-interval '%d seconds'", seconds))
	}
	left := func() int {
		t.Helper()
		w := d.send(t, "GET", "me", nil)
		status(t, w, 200)
		n, err := strconv.Atoi(w.Header().Get("X-Session-Seconds"))
		if err != nil {
			t.Fatal("missing X-Session-Seconds")
		}
		return n
	}
	idle(600)
	for range 3 {
		if n := left(); n < 295 || n > 300 {
			t.Fatalf("identity checks changed the deadline: %d s left, want 300", n)
		}
	}
	status(t, d.send(t, "GET", "wallet", nil), 200)
	if n := left(); n < 895 || n > 900 {
		t.Fatalf("wallet use left %d s, want 900", n)
	}
	// A stale tab of another user is refused, so it is not use either.
	idle(600)
	stranger := d
	stranger.id = "00000000-0000-4000-8000-000000000009"
	if w := stranger.send(t, "GET", "wallet", nil); w.Code != 403 {
		t.Fatalf("another actor: got %d, want 403", w.Code)
	}
	if n := left(); n > 300 {
		t.Fatalf("a refused request extended the session to %d s", n)
	}
	status(t, d.send(t, "GET", "wallet", nil), 200)
	// Reads must not turn into writes: at most one update per minute.
	f.exec(t, "CREATE TABLE public.mark AS SELECT xmin::text AS version FROM app.sessions")
	status(t, d.send(t, "GET", "wallet", nil), 200)
	f.check(t, "no write within a minute", "SELECT (SELECT xmin::text FROM app.sessions)=(SELECT version FROM public.mark)")

	idle(885)
	d.alive(t, "just before the limit", 200)
	idle(901)
	d.alive(t, "after the limit", 401)
	w := d.send(t, "GET", "wallet", nil)
	status(t, w, 401)
	if _, err := f.app.Exec(t.Context(), "SELECT app.touch_session(token_digest) FROM app.sessions"); err != nil {
		t.Fatal(err)
	}
	d.alive(t, "a late touch must not revive it", 401)

	// Constant use still ends at the absolute limit.
	idle(0)
	f.exec(t, "UPDATE app.sessions SET expires_at=clock_timestamp()+interval '100 seconds'")
	if n := left(); n < 95 || n > 100 {
		t.Fatalf("%d s left, want the absolute 100", n)
	}
	f.exec(t, "UPDATE app.sessions SET expires_at=clock_timestamp()")
	d.alive(t, "after the absolute limit", 401)
}

// AUTH-05: changing the password needs the current one and ends every other session.
func TestChangePassword(t *testing.T) {
	f := sessions(t, "change")
	d := f.device(t, "signup", phrase)
	stolen := f.device(t, "login", phrase)

	w := d.send(t, "POST", "password", change("not the right passphrase", nextPhrase))
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != `{"error":"wrong_password"}` || len(w.Result().Cookies()) != 0 {
		t.Fatalf("wrong current password: got %d", w.Code)
	}
	for _, body := range []map[string]string{
		change(phrase, "too short"), change(phrase, phrase), {"password": nextPhrase}, {"current": phrase},
		{"current": phrase, "password": nextPhrase, "handle": "alice"},
	} {
		status(t, d.send(t, "POST", "password", body), 400)
	}
	stranger := d
	stranger.id = "22222222-2222-4222-8222-222222222222"
	if w := stranger.send(t, "POST", "password", change(phrase, nextPhrase)); w.Code != 403 {
		t.Fatalf("a stale tab may not change it: got %d", w.Code)
	}
	status(t, device{f: f, id: d.id}.send(t, "POST", "password", change(phrase, nextPhrase)), 401)
	stolen.alive(t, "after refused changes", 200)

	w = d.send(t, "POST", "password", change(phrase, nextPhrase))
	if w.Code != 204 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("change: got %d", w.Code)
	}
	fresh := d
	fresh.cookie = w.Result().Cookies()[0]
	if fresh.cookie.Value == d.cookie.Value || !fresh.cookie.HttpOnly || fresh.cookie.MaxAge != 43200 {
		t.Fatal("expected a new session cookie")
	}
	fresh.alive(t, "this device", 200)
	d.alive(t, "old cookie", 401)
	stolen.alive(t, "other device", 401)
	f.counts(t, 1, 1)
	status(t, f.call(request(t.Context(), "login", "alice", phrase)), 401)
	f.device(t, "login", nextPhrase)

	// The runtime keeps no direct way to rewrite a user or a session.
	for _, sql := range []string{"UPDATE app.users SET auth_version=1", "UPDATE app.sessions SET auth_version=1, last_seen_at=now()"} {
		if _, err := f.app.Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "42501") {
			t.Fatalf("expected no privilege: %s", sql)
		}
	}
}

// pause holds session inserts of auth version 1 until the returned function runs.
func (f fixture) pause(t *testing.T) (waiting func() bool, release func()) {
	t.Helper()
	f.exec(t, `CREATE FUNCTION app.pause() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            IF NEW.auth_version=1 THEN PERFORM pg_advisory_xact_lock(5); END IF;
            RETURN NEW;
        END $$;
        CREATE TRIGGER pause BEFORE INSERT ON app.sessions FOR EACH ROW EXECUTE FUNCTION app.pause();
        SELECT pg_advisory_lock(5)`)
	return func() bool {
			var n int
			err := f.observe.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted").Scan(&n)
			return err == nil && n > 0
		}, func() {
			t.Helper()
			f.exec(t, "SELECT pg_advisory_unlock(5)")
		}
}

// AUTH-05: the attacker's sign-in has already checked the old password when the
// owner changes it. Its session is written last and must still be worthless.
func TestSignInDuringPasswordChange(t *testing.T) {
	for _, route := range []string{"password", "logout-all"} {
		t.Run(route, func(t *testing.T) {
			f := sessions(t, "race_"+strings.ReplaceAll(route, "-", "_"))
			owner := f.device(t, "signup", phrase)
			waiting, release := f.pause(t)
			late := make(chan *httptest.ResponseRecorder, 1)
			go func() { late <- f.call(request(t.Context(), "login", "alice", phrase)) }()
			f.waitFor(t, "sign-in at its session insert", waiting)
			body := map[string]string{}
			if route == "password" {
				body = change(phrase, nextPhrase)
			}
			if w := owner.send(t, "POST", route, body); w.Code != 204 {
				t.Fatalf("%s during a sign-in: got %d", route, w.Code)
			}
			release()
			w := <-late
			for _, cookie := range w.Result().Cookies() {
				device{f, cookie, owner.id}.alive(t, "session from the old password", 401)
			}
			f.check(t, "the late session was really written", "SELECT count(*)=1 FROM app.sessions WHERE auth_version=1")
		})
	}
}

// AUTH-05: the other order. The change commits after the sign-in checked the old
// password, but before it writes the session. The refused sign-in must also
// leave the session that this browser already had.
func TestSignInAfterVersionChange(t *testing.T) {
	f := sessions(t, "late_insert")
	owner := f.device(t, "signup", phrase)
	f.exec(t, "BEGIN; LOCK TABLE app.sessions IN ACCESS EXCLUSIVE MODE")
	late := make(chan *httptest.ResponseRecorder, 1)
	go func() { late <- f.call(request(t.Context(), "login", "alice", phrase, owner.cookie)) }()
	f.waitFor(t, "sign-in before its session insert", func() bool {
		var n int
		err := f.observe.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE relation='app.sessions'::regclass AND NOT granted").Scan(&n)
		return err == nil && n > 0
	})
	f.exec(t, "UPDATE app.users SET auth_version=2; COMMIT")
	if w := <-late; w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("a sign-in with an outdated password: got %d, want 401 without a cookie", w.Code)
	}
	f.check(t, "nothing was written or removed", "SELECT count(*)=1 AND bool_and(auth_version=1) FROM app.sessions")
}

// AUTH-05: two changes that both checked the same old password cannot both win.
func TestConcurrentPasswordChanges(t *testing.T) {
	f := sessions(t, "two_changes")
	first, second := f.device(t, "signup", phrase), f.device(t, "login", phrase)
	f.exec(t, "BEGIN; SELECT FROM app.users FOR UPDATE")
	results := make(chan *httptest.ResponseRecorder, 2)
	go func() { results <- first.send(t, "POST", "password", change(phrase, nextPhrase)) }()
	go func() {
		results <- second.send(t, "POST", "password", change(phrase, "yet another fixture passphrase"))
	}()
	f.waitFor(t, "both changes", func() bool {
		// This connection holds a transaction, which keeps its first list of
		// backends. Without a refresh a connection opened later stays unseen.
		f.exec(t, "SELECT pg_stat_clear_snapshot()")
		var n int
		err := f.observe.QueryRow(t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type='Lock'").Scan(&n)
		return err == nil && n == 2
	})
	f.exec(t, "COMMIT")
	codes := map[int]int{}
	for range 2 {
		codes[(<-results).Code]++
	}
	if codes[204] != 1 || codes[401] != 1 {
		t.Fatalf("got %v, want one 204 and one 401", codes)
	}
	f.check(t, "one change", "SELECT count(*)=1 AND bool_and(auth_version=2) FROM app.users")
	f.counts(t, 1, 1)
}

func TestLogoutEverywhere(t *testing.T) {
	f := sessions(t, "everywhere")
	first, second := f.device(t, "signup", phrase), f.device(t, "login", phrase)
	w := first.send(t, "POST", "logout-all", map[string]string{})
	if w.Code != 204 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout-all: got %d, want 204 and a cleared cookie", w.Code)
	}
	first.alive(t, "this device", 401)
	second.alive(t, "other device", 401)
	f.counts(t, 1, 0)
	f.device(t, "login", phrase)
	// The previous image inserts sessions without a version.
	f.exec(t, "UPDATE app.users SET auth_version=1")
	if _, err := f.app.Exec(t.Context(), `INSERT INTO app.sessions(token_digest,user_id) SELECT sha256('x'),id FROM app.users`); err != nil {
		t.Fatal(err)
	}
	f.check(t, "default version", "SELECT bool_and(auth_version=1) FROM app.sessions WHERE token_digest=sha256('x')")
}

// AUTH-05: the route must not become a faster way to guess a password.
func TestPasswordGuessLimit(t *testing.T) {
	f := sessions(t, "guesses")
	owner := f.device(t, "signup", phrase)
	const thief = "198.51.100.7:1000"
	for i := range 10 {
		if w := owner.send(t, "POST", "password", change("wrong passphrase number x", nextPhrase), thief); w.Code != 422 {
			t.Fatalf("guess %d: got %d", i+1, w.Code)
		}
	}
	w := owner.send(t, "POST", "password", change(phrase, nextPhrase), thief)
	status(t, w, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	login := request(t.Context(), "login", "alice", phrase)
	login.RemoteAddr = thief
	status(t, f.call(login), 429)
	// A thief who keeps trying must not stop the owner from ending the sessions.
	for range 25 {
		owner.send(t, "POST", "password", change("wrong passphrase number x", nextPhrase), thief)
	}
	w = owner.send(t, "POST", "password", change(phrase, nextPhrase))
	if w.Code != 204 {
		t.Fatalf("the owner's own network is locked out: got %d", w.Code)
	}
	owner.cookie = w.Result().Cookies()[0]
	if w := owner.send(t, "POST", "logout-all", map[string]string{}); w.Code != 204 {
		t.Fatalf("logout-all is locked out: got %d", w.Code)
	}
}
