// nexxo-fp: 6fa7117f
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"nexxo.local/wallet/internal/edge"
)

// An assistant signs in with OAuth 2.1: the user allows it on a page of the
// wallet, a code travels through the browser, and the assistant trades it at
// TokenPath for a short access token and a refresh token.

const (
	// TokenPath must sit outside edge.Middleware, because no page calls it.
	TokenPath = "/token"

	readRight    = "wallet:read"
	prepareRight = "transfers:prepare"
	bothRights   = readRight + " " + prepareRight

	refreshTokenPrefix = "nxr_"
	maxForm            = 8192
	maxState           = 2048
	// It comes back inside a JSON body of 8 KB, together with the password.
	maxRequest = 7000
	// Few connections of the pool, so a rush here cannot hold up a transfer.
	tokenSlots = 2
	// The hosted Claude serves many users from few addresses.
	tokensPerMinute = 300
)

// agentClient is an assistant that may sign in. The values are copied from the
// metadata document at its ID. The wallet never fetches a document that a request names.
type agentClient struct {
	name     string
	redirect string // exact, or empty for a program on the user's computer
}

var agentClients = map[string]agentClient{
	"https://claude.ai/oauth/mcp-oauth-client-metadata":   {"Claude", "https://claude.ai/api/mcp/auth_callback"},
	"https://claude.ai/oauth/claude-code-client-metadata": {"Claude Code", ""},
}

// A local program listens on a port that is free at the moment.
var loopbackRedirect = regexp.MustCompile(`^http://(?:localhost|127\.0\.0\.1)(?::([1-9][0-9]{0,4}))?/callback$`)

func (c agentClient) accepts(redirect string) bool {
	if c.redirect != "" {
		return redirect == c.redirect
	}
	match := loopbackRedirect.FindStringSubmatch(redirect)
	if match == nil || match[1] == "" {
		return match != nil
	}
	_, err := strconv.ParseUint(match[1], 10, 16)
	return err == nil
}

// approval is a request that an assistant sent through the browser.
type approval struct {
	clientID  string
	client    agentClient
	redirect  string
	state     []string
	challenge []byte
	prepare   bool
	// problem is what the assistant hears instead of a code, one of the constants
	// below. Empty means none.
	problem string
}

// parseApproval reports false for an unknown client or address. Nobody may be
// sent there, not even with an error. Every other problem goes back to the assistant.
func (s *Service) parseApproval(raw string) (a approval, ok bool) {
	query, err := url.ParseQuery(raw)
	if err != nil || len(query["client_id"]) != 1 || len(query["redirect_uri"]) != 1 {
		return a, false
	}
	a.clientID, a.redirect, a.state = query.Get("client_id"), query.Get("redirect_uri"), query["state"]
	if a.client, ok = agentClients[a.clientID]; !ok || !a.client.accepts(a.redirect) {
		return a, false
	}
	challenge, err := tokenEncoding.DecodeString(query.Get("code_challenge"))
	a.challenge = challenge
	scope := strings.Fields(query.Get("scope"))
	a.prepare = slices.Contains(scope, prepareRight)
	unknown := func(right string) bool { return right != readRight && right != prepareRight }
	switch {
	case repeated(query) || len(raw) > maxRequest || len(query.Get("state")) > maxState || !query.Has("response_type"):
		a.problem = "invalid_request"
	case query.Get("response_type") != "code":
		a.problem = "unsupported_response_type"
	case err != nil || len(challenge) != sha256.Size || query.Get("code_challenge_method") != "S256":
		a.problem = "invalid_request"
	case !slices.Contains(scope, readRight) || slices.ContainsFunc(scope, unknown):
		a.problem = "invalid_scope"
	case query.Get("resource") != s.AgentEndpoint:
		a.problem = "invalid_target"
	}
	return a, true
}

func repeated(values url.Values) bool {
	for _, value := range values {
		if len(value) != 1 {
			return true
		}
	}
	return false
}

// answer is the address that carries one result back to the assistant.
func (s *Service) answer(a approval, name, value string) string {
	query := url.Values{name: {value}, "iss": {s.Origin}}
	if len(a.state) == 1 {
		query.Set("state", a.state[0])
	}
	return a.redirect + "?" + query.Encode()
}

// readApproval completes the response on false.
func (s *Service) readApproval(w http.ResponseWriter, r *http.Request, raw string) (approval, bool) {
	a, ok := s.parseApproval(raw)
	if !ok {
		event(w, r, "client_unknown", http.StatusBadRequest)
		edge.Fail(w, http.StatusBadRequest, "unknown_client")
	}
	return a, ok
}

// assistantOff completes the response if this server has no /mcp.
func (s *Service) assistantOff(w http.ResponseWriter, r *http.Request) bool {
	if s.AgentEndpoint != "" {
		return false
	}
	event(w, r, "assistant_off", http.StatusServiceUnavailable)
	edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
	return true
}

// reviewApproval tells the page what to ask. It stores nothing.
func (s *Service) reviewApproval(w http.ResponseWriter, r *http.Request, _ edge.User) {
	if s.assistantOff(w, r) {
		return
	}
	a, ok := s.readApproval(w, r, r.URL.RawQuery)
	if !ok {
		return
	}
	refusal := a.problem
	if refusal == "" {
		refusal = "access_denied"
	} else {
		event(w, r, "approval_"+refusal, http.StatusOK)
	}
	host, _ := url.Parse(a.redirect) // accepted above
	edge.JSON(w, http.StatusOK, struct {
		Client    string `json:"client"`
		Host      string `json:"host"`
		Local     bool   `json:"local"`
		Prepare   bool   `json:"prepare"`
		Valid     bool   `json:"valid"`
		RefuseURL string `json:"refuseUrl"`
	}{a.client.name, host.Host, a.client.redirect == "", a.prepare, a.problem == "", s.answer(a, "error", refusal)})
}

// approve asks for the password, like the creation of a token: what comes out
// of it outlives the session.
func (s *Service) approve(w http.ResponseWriter, r *http.Request, user edge.User) {
	if s.assistantOff(w, r) {
		return
	}
	var body struct {
		Request  *string `json:"request"`
		Password *string `json:"password"`
		Prepare  *bool   `json:"prepare"`
	}
	if !edge.StrictJSON(w, r, &body) {
		return
	}
	if body.Request == nil || body.Password == nil || body.Prepare == nil {
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	a, ok := s.readApproval(w, r, *body.Request)
	if !ok {
		return
	}
	if a.problem == "" && *body.Prepare && !a.prepare {
		a.problem = "invalid_scope"
	}
	if a.problem != "" {
		event(w, r, "approval_"+a.problem, http.StatusBadRequest)
		edge.Fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	network, ok := s.admitNetwork(w, r, &s.loginAddresses, 30)
	if !ok {
		return
	}
	version, ok := s.confirmPassword(w, r, user.Handle, network, *body.Password)
	if !ok {
		return
	}
	raw := newSecret()
	code, digest := tokenEncoding.EncodeToString(raw), edge.AudienceDigest(s.AgentEndpoint, raw)
	err := s.endSessions(r, "SELECT app.approve_grant($1,$2,$3,$4,$5,$6,$7,$8)",
		version, digest, a.clientID, a.client.name, a.redirect, a.challenge, *body.Prepare)
	var rejected *pgconn.PgError
	switch {
	case errors.As(err, &rejected) && rejected.Code == "AG002":
		event(w, r, "too_many_tokens", http.StatusConflict)
		edge.Fail(w, http.StatusConflict, "too_many_tokens")
	case err != nil:
		fail(w, r, err)
	default:
		done(w, r, "agent_approved", http.StatusOK)
		edge.JSON(w, http.StatusOK, struct {
			RedirectURL string `json:"redirectUrl"`
		}{s.answer(a, "code", code)})
	}
}

const secretBytes = 32

func newSecret() []byte {
	raw := make([]byte, secretBytes)
	rand.Read(raw)
	return raw
}

// A refresh token is the name of its connection and a secret.
// With the name an old token is recognised without keeping every one of them.
func splitRefreshToken(token string) (family, secret []byte) {
	encoded, ours := strings.CutPrefix(token, refreshTokenPrefix)
	raw, err := tokenEncoding.DecodeString(encoded)
	if !ours || err != nil || len(raw) != 2*secretBytes {
		return nil, nil
	}
	return raw[:secretBytes], raw[secretBytes:]
}

// tokenPair is a new access token and a new refresh token of one family.
type tokenPair struct {
	access, refresh                           string
	familyDigest, refreshDigest, accessDigest []byte
}

func (s *Service) newTokenPair(family []byte) tokenPair {
	access, secret := newSecret(), newSecret()
	digest := sha256.Sum256(secret)
	return tokenPair{
		access:        agentTokenPrefix + tokenEncoding.EncodeToString(access),
		refresh:       refreshTokenPrefix + tokenEncoding.EncodeToString(slices.Concat(family, secret)),
		familyDigest:  edge.AudienceDigest(s.AgentEndpoint, family),
		refreshDigest: digest[:],
		accessDigest:  edge.AudienceDigest(s.AgentEndpoint, access),
	}
}

// RFC 7636: 43 to 128 of these characters.
var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

var formContentType = regexp.MustCompile(`(?i)^application/x-www-form-urlencoded[ \t]*(;[ \t]*charset[ \t]*=[ \t]*"?utf-8"?[ \t]*)?$`)

// Token trades a code or a refresh token for new tokens. It must sit outside
// edge.Middleware. It reads no cookie and refuses every request with an origin.
// An assistant forgets its connection when it hears invalid_grant, so trouble
// on our side must never sound like that.
func (s *Service) Token(w http.ResponseWriter, r *http.Request) {
	edge.Begin(w, s.live)
	if len(r.Header.Values("Origin")) != 0 {
		edge.Reject(w, r, http.StatusForbidden, "forbidden", "origin_rejected")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		edge.Reject(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method_rejected")
		return
	}
	if _, ok := s.admitNetwork(w, r, &s.tokenAddresses, tokensPerMinute); !ok {
		return
	}
	form, ok := readForm(w, r)
	if !ok {
		return
	}
	refuse := func(code, outcome string) { edge.Reject(w, r, http.StatusBadRequest, code, outcome) }
	if _, known := agentClients[form.Get("client_id")]; !known {
		refuse("invalid_client", "client_unknown")
		return
	}
	var sql string
	var args []any
	var pair tokenPair
	switch form.Get("grant_type") {
	case "authorization_code":
		verifier := form.Get("code_verifier")
		if form.Get("code") == "" || form.Get("redirect_uri") == "" || !verifierPattern.MatchString(verifier) {
			refuse("invalid_request", "form_rejected")
			return
		}
		code, err := tokenEncoding.DecodeString(form.Get("code"))
		if err != nil || len(code) != secretBytes {
			refuse("invalid_grant", "code_unknown")
			return
		}
		challenge := sha256.Sum256([]byte(verifier))
		pair = s.newTokenPair(newSecret())
		sql = "SELECT 'code_' || outcome, can_prepare, seconds FROM app.redeem_code($1,$2,$3,$4,$5,$6,$7)"
		args = []any{edge.AudienceDigest(s.AgentEndpoint, code), form.Get("client_id"), form.Get("redirect_uri"), challenge[:], pair.familyDigest, pair.refreshDigest, pair.accessDigest}
	case "refresh_token":
		if form.Get("refresh_token") == "" {
			refuse("invalid_request", "form_rejected")
			return
		}
		family, secret := splitRefreshToken(form.Get("refresh_token"))
		if family == nil {
			refuse("invalid_grant", "refresh_unknown")
			return
		}
		old := sha256.Sum256(secret)
		pair = s.newTokenPair(family)
		sql = "SELECT 'refresh_' || outcome, can_prepare, seconds FROM app.refresh_grant($1,$2,$3,$4,$5)"
		args = []any{form.Get("client_id"), pair.familyDigest, old[:], pair.refreshDigest, pair.accessDigest}
	case "":
		refuse("invalid_request", "form_rejected")
		return
	default:
		refuse("unsupported_grant_type", "form_rejected")
		return
	}
	// Required on both ways, so that a token for another server is never asked here.
	if form.Get("resource") != s.AgentEndpoint {
		refuse("invalid_target", "target_rejected")
		return
	}
	outcome, prepare, seconds, err := s.trade(r.Context(), sql, args)
	if err != nil {
		fail(w, r, err)
		return
	}
	switch outcome {
	case "code_granted":
		done(w, r, "agent_connected", http.StatusOK)
	case "refresh_refreshed":
	case "code_too_many":
		refuse("invalid_grant", "too_many_tokens")
		return
	default:
		refuse("invalid_grant", outcome)
		return
	}
	scope := readRight
	if prepare {
		scope = bothRights
	}
	edge.JSON(w, http.StatusOK, struct {
		Access  string `json:"access_token"`
		Type    string `json:"token_type"`
		Expires int    `json:"expires_in"`
		Refresh string `json:"refresh_token"`
		Scope   string `json:"scope"`
	}{pair.access, "Bearer", seconds, pair.refresh, scope})
}

// trade runs one statement, which is one transaction, in a slot of its own.
func (s *Service) trade(ctx context.Context, sql string, args []any) (outcome string, prepare bool, seconds int, err error) {
	patience := time.NewTimer(slotPatience)
	defer patience.Stop()
	select {
	case s.tokenSlots <- struct{}{}:
	case <-patience.C:
		return "", false, 0, errBusy
	case <-ctx.Done():
		return "", false, 0, ctx.Err()
	}
	defer func() { <-s.tokenSlots }()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	err = s.pool.QueryRow(ctx, sql, args...).Scan(&outcome, &prepare, &seconds)
	return outcome, prepare, seconds, err
}

// readForm accepts each parameter once. On false the response is complete.
func readForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxForm+1))
	if len(body) > maxForm {
		edge.Reject(w, r, http.StatusRequestEntityTooLarge, "too_large", "form_rejected")
		return nil, false
	}
	types := r.Header.Values("Content-Type")
	form, invalid := url.ParseQuery(string(body))
	if err != nil || invalid != nil || len(types) != 1 || !formContentType.MatchString(types[0]) || repeated(form) {
		edge.Reject(w, r, http.StatusBadRequest, "invalid_request", "form_rejected")
		return nil, false
	}
	return form, true
}

// protectedResource is RFC 9728 and tells an assistant where to sign in.
func (s *Service) protectedResource(w http.ResponseWriter, _ *http.Request) {
	edge.JSON(w, http.StatusOK, struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
		Scopes   []string `json:"scopes_supported"`
		Methods  []string `json:"bearer_methods_supported"`
	}{s.AgentEndpoint, []string{s.Origin}, []string{readRight, prepareRight}, []string{"header"}})
}

// authorizationServer is RFC 8414. Nobody can register a client here.
func (s *Service) authorizationServer(w http.ResponseWriter, _ *http.Request) {
	edge.JSON(w, http.StatusOK, struct {
		Issuer        string   `json:"issuer"`
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		Scopes        []string `json:"scopes_supported"`
		Responses     []string `json:"response_types_supported"`
		Grants        []string `json:"grant_types_supported"`
		ClientAuth    []string `json:"token_endpoint_auth_methods_supported"`
		Challenges    []string `json:"code_challenge_methods_supported"`
		ClientByURL   bool     `json:"client_id_metadata_document_supported"`
		NamesIssuer   bool     `json:"authorization_response_iss_parameter_supported"`
	}{s.Origin, s.Origin + "/authorize", s.Origin + TokenPath, []string{readRight, prepareRight}, []string{"code"},
		[]string{"authorization_code", "refresh_token"}, []string{"none"}, []string{"S256"}, true, true})
}
