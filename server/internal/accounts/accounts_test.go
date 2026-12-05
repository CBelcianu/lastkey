package accounts_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/accounts"
	"github.com/CBelcianu/lastkey/server/internal/db/dbtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ctx = context.Background()

// site is the game server with accounts mounted, and a browser for it.
type site struct {
	t    *testing.T
	acc  *accounts.Accounts
	pool *pgxpool.Pool
	idp  *fakeIDP
	srv  *httptest.Server
}

func newSite(t *testing.T) *site { return newSiteWith(t, nil) }

// newSiteWith is a site whose account deletion also runs eraser.
func newSiteWith(t *testing.T, eraser accounts.Eraser) *site {
	s := &site{t: t, pool: dbtest.New(t), idp: newFakeIDP(t)}
	var h http.Handler
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/whoami" { // stands in for the WebSocket handler
			u := s.acc.Identify(r)
			json.NewEncoder(w).Encode(map[string]any{"id": u.ID, "username": u.Username, "signedIn": u.SignedIn()})
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.srv.Close)
	acc, err := accounts.New(s.pool, accounts.Config{
		PublicURL:          s.srv.URL,
		GoogleClientID:     "lastkey-test",
		GoogleClientSecret: "secret",
		SessionKey:         []byte(strings.Repeat("k", 32)),
		Issuer:             s.idp.URL,
		Eraser:             eraser,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.acc, h = acc, acc.Handler()
	return s
}

type browser struct {
	s      *site
	client *http.Client
}

func (s *site) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{s, &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *browser) do(method, path, body string, origin bool) *http.Response {
	b.s.t.Helper()
	target := path
	if !strings.HasPrefix(path, "http") {
		target = b.s.srv.URL + path
	}
	req, _ := http.NewRequest(method, target, strings.NewReader(body))
	if origin {
		req.Header.Set("Origin", b.s.srv.URL)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.s.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func (b *browser) getJSON(path string, into any) int {
	b.s.t.Helper()
	resp, err := b.client.Get(b.s.srv.URL + path)
	if err != nil {
		b.s.t.Fatal(err)
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(into)
	return resp.StatusCode
}

// signIn goes through Google sign-in as sub and returns where the game
// finally sent the browser.
func (b *browser) signIn(sub string, edit func(map[string]any)) string {
	b.s.t.Helper()
	resp := b.do("GET", "/auth/google/login?return=/play", "", false)
	if resp.StatusCode != http.StatusFound {
		b.s.t.Fatalf("login: status %d", resp.StatusCode)
	}
	state, code := b.s.idp.approve(b.s.t, resp.Header.Get("Location"), sub, edit)
	resp = b.do("GET", "/auth/google/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code), "", false)
	return resp.Header.Get("Location")
}

type me struct {
	Username      string
	PendingSignup bool
	Error         string
}

type who struct {
	ID       int64
	Username string
	SignedIn bool
}

func (b *browser) whoami() who {
	var w who
	b.getJSON("/whoami", &w)
	return w
}

func TestSignUpThenSignInAgain(t *testing.T) {
	s := newSite(t)
	b := s.browser()

	if to := b.signIn("google-ada", nil); to != "/play" {
		t.Fatalf("after Google, sent to %q, want /play", to)
	}
	var m me
	if code := b.getJSON("/api/me", &m); code != 200 || !m.PendingSignup {
		t.Fatalf("new player: %d %+v, want a pending signup", code, m)
	}
	if b.whoami().SignedIn {
		t.Fatal("signed in before choosing a username")
	}

	if resp := b.do("POST", "/api/me/username", `{"username":"Ada"}`, true); resp.StatusCode != 200 {
		t.Fatalf("choose username: status %d", resp.StatusCode)
	}
	if w := b.whoami(); !w.SignedIn || w.Username != "Ada" {
		t.Fatalf("Identify = %+v", w)
	}
	m = me{}
	b.getJSON("/api/me", &m)
	if m.Username != "Ada" || m.PendingSignup {
		t.Fatalf("/api/me = %+v", m)
	}
	var stored int
	s.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE google_sub = 'google-ada'").Scan(&stored)
	if stored != 1 {
		t.Fatal("user not stored by Google ID")
	}

	// Another device: the same Google account signs straight in.
	other := s.browser()
	other.signIn("google-ada", nil)
	if w := other.whoami(); w.Username != "Ada" {
		t.Fatalf("returning player: %+v", w)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	b.signIn("google-ada", nil)
	resp, _ := b.client.Post(s.srv.URL+"/api/me/username", "application/json", strings.NewReader(`{"username":"ada"}`))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without Origin: status %d, want 403", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", s.srv.URL+"/api/me/username", strings.NewReader(`{"username":"ada"}`))
	req.Header.Set("Origin", "https://evil.example")
	if resp, _ := b.client.Do(req); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST from another site: status %d, want 403", resp.StatusCode)
	}

	resp = b.do("POST", "/api/me/username", `{"username":"ada"}`, true)
	var c *http.Cookie
	for _, k := range resp.Cookies() {
		if k.Name == "lk_session" {
			c = k
		}
	}
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Domain != "" || c.Path != "/" || c.MaxAge != 30*24*3600 {
		t.Fatalf("session cookie = %+v", c)
	}
	var hashLen int
	s.pool.QueryRow(ctx, "SELECT length(token_hash) FROM sessions").Scan(&hashLen)
	if hashLen != 32 {
		t.Fatalf("stored token is %d bytes, want a 32-byte SHA-256", hashLen)
	}
	var plain int
	s.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE token_hash = $1", []byte(c.Value)).Scan(&plain)
	if plain != 0 {
		t.Fatal("the raw token is stored")
	}
}

func TestBadSignInsAreRejected(t *testing.T) {
	s := newSite(t)
	cases := map[string]func(map[string]any){
		"wrong nonce":     func(c map[string]any) { c["nonce"] = "other" },
		"expired token":   func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() },
		"other client ID": func(c map[string]any) { c["aud"] = "someone-else" },
		"other issuer":    func(c map[string]any) { c["iss"] = "https://evil.example" },
	}
	for name, edit := range cases {
		b := s.browser()
		if to := b.signIn("google-x", edit); to != "/?signin=failed" {
			t.Errorf("%s: sent to %q, want /?signin=failed", name, to)
		}
		var m me
		if b.getJSON("/api/me", &m); m.PendingSignup {
			t.Errorf("%s: sign-in went through", name)
		}
	}

	// A forged state, a missing login cookie, and a code without its PKCE
	// verifier (stolen by another browser).
	b := s.browser()
	resp := b.do("GET", "/auth/google/login", "", false)
	_, code := s.idp.approve(t, resp.Header.Get("Location"), "google-x", nil)
	if to := b.do("GET", "/auth/google/callback?state=forged&code="+code, "", false).Header.Get("Location"); to != "/?signin=failed" {
		t.Errorf("forged state: sent to %q", to)
	}
	thief := s.browser()
	resp = b.do("GET", "/auth/google/login", "", false)
	state, code := s.idp.approve(t, resp.Header.Get("Location"), "google-x", nil)
	if to := thief.do("GET", "/auth/google/callback?state="+state+"&code="+code, "", false).Header.Get("Location"); to != "/?signin=expired" {
		t.Errorf("no login cookie: sent to %q", to)
	}
	// An attacker with a stolen code and their own valid login: the state
	// matches their cookie, but their PKCE verifier doesn't match the code.
	other := s.browser()
	ownURL, _ := url.Parse(other.do("GET", "/auth/google/login", "", false).Header.Get("Location"))
	ownState := ownURL.Query().Get("state")
	if to := other.do("GET", "/auth/google/callback?state="+ownState+"&code="+code, "", false).Header.Get("Location"); to != "/?signin=failed" {
		t.Errorf("someone else's code: sent to %q", to)
	}
}

func TestReturnAddressStaysOnSite(t *testing.T) {
	s := newSite(t)
	for _, ret := range []string{"https://evil.example", "//evil.example", "/\\evil.example", "javascript:alert(1)"} {
		b := s.browser()
		resp := b.do("GET", "/auth/google/login?return="+url.QueryEscape(ret), "", false)
		state, code := s.idp.approve(t, resp.Header.Get("Location"), "google-r", nil)
		to := b.do("GET", "/auth/google/callback?state="+state+"&code="+code, "", false).Header.Get("Location")
		if to != "/" {
			t.Errorf("return=%q sent the player to %q", ret, to)
		}
	}
}

func TestUsernameRules(t *testing.T) {
	s := newSite(t)
	ada := s.browser()
	ada.signIn("google-ada", nil)
	for _, bad := range []string{`{"username":"ab"}`, `{"username":"seventeen_letters"}`, `{"username":"has space"}`, `{"username":"émile"}`, `nope`} {
		if code := ada.do("POST", "/api/me/username", bad, true).StatusCode; code != 400 {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}
	ada.do("POST", "/api/me/username", `{"username":"Ada"}`, true)

	bob := s.browser()
	bob.signIn("google-bob", nil)
	if code := bob.do("POST", "/api/me/username", `{"username":"ADA"}`, true).StatusCode; code != 409 {
		t.Fatalf("taken (other case): status %d, want 409", code)
	}
	if code := bob.do("POST", "/api/me/username", `{"username":"bob_1"}`, true).StatusCode; code != 200 {
		t.Fatalf("free name: status %d", code)
	}

	// A rename is allowed, then not again for 30 days.
	if code := ada.do("POST", "/api/me/username", `{"username":"ada-l"}`, true).StatusCode; code != 200 {
		t.Fatalf("first rename: status %d", code)
	}
	if w := ada.whoami(); w.Username != "ada-l" {
		t.Fatalf("Identify after rename = %+v (cached old name?)", w)
	}
	if code := ada.do("POST", "/api/me/username", `{"username":"ada-2"}`, true).StatusCode; code != 403 {
		t.Fatalf("second rename within 30 days: status %d, want 403", code)
	}
	s.pool.Exec(ctx, "UPDATE users SET username_changed_at = now() - interval '31 days'")
	if code := ada.do("POST", "/api/me/username", `{"username":"ada-2"}`, true).StatusCode; code != 200 {
		t.Fatalf("rename after 30 days: status %d", code)
	}
}

func TestLogoutAndExpiry(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	b.signIn("google-ada", nil)
	b.do("POST", "/api/me/username", `{"username":"ada"}`, true)
	if code := b.do("POST", "/auth/logout", "", true).StatusCode; code != 204 {
		t.Fatalf("logout: status %d", code)
	}
	if b.whoami().SignedIn {
		t.Fatal("still signed in after logout")
	}
	var n int
	s.pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&n)
	if n != 0 {
		t.Fatal("session row kept after logout")
	}

	// An expired session is a guest (a fresh site, so nothing is cached).
	b.signIn("google-ada", nil)
	s.pool.Exec(ctx, "UPDATE sessions SET expires_at = now() - interval '1 second'")
	s2 := newSiteOn(t, s)
	b.s = s2
	if b.whoami().SignedIn {
		t.Fatal("expired session still signs in")
	}

	// Signing in again deletes the expired session.
	b.signIn("google-ada", nil)
	s.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE expires_at <= now()").Scan(&n)
	if n != 0 {
		t.Fatal("expired session row kept after signing in again")
	}
}

// newSiteOn is a second game node on the same database and provider.
func newSiteOn(t *testing.T, s *site) *site {
	acc, err := accounts.New(s.pool, accounts.Config{
		PublicURL: s.srv.URL, GoogleClientID: "lastkey-test", GoogleClientSecret: "secret",
		SessionKey: []byte(strings.Repeat("k", 32)), Issuer: s.idp.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	s2 := *s
	s2.acc = acc
	h := acc.Handler()
	s2.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/whoami" {
			u := acc.Identify(r)
			json.NewEncoder(w).Encode(map[string]any{"id": u.ID, "username": u.Username, "signedIn": u.SignedIn()})
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s2.srv.Close)
	// Same host, another port: cookies don't depend on the port, so a
	// browser's session carries over.
	return &s2
}

func TestSessionsRenewWhenHalfUsed(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	b.signIn("google-ada", nil)
	b.do("POST", "/api/me/username", `{"username":"ada"}`, true)
	s.pool.Exec(ctx, "UPDATE sessions SET expires_at = now() + interval '10 days'")

	b.s = newSiteOn(t, s) // a node that hasn't cached the old expiry
	resp, _ := b.client.Get(b.s.srv.URL + "/api/me")
	renewed := false
	for _, c := range resp.Cookies() {
		renewed = renewed || (c.Name == "lk_session" && c.MaxAge == 30*24*3600)
	}
	var days float64
	s.pool.QueryRow(ctx, "SELECT extract(epoch FROM expires_at - now()) / 86400 FROM sessions").Scan(&days)
	if !renewed || days < 29.9 {
		t.Fatalf("renewed cookie %v, session expires in %.1f days; want both 30 days", renewed, days)
	}
}

func TestIdentifyIsAGuestWhenTheDatabaseIsDown(t *testing.T) {
	s := newSite(t)
	b := s.browser()
	b.signIn("google-ada", nil)
	b.do("POST", "/api/me/username", `{"username":"ada"}`, true)

	b.whoami() // this node has now validated the session

	// A second node that has never seen this session, with no database.
	s2 := newSiteOn(t, s)
	jarCookies := b.client.Jar.Cookies(mustURL(s.srv.URL))
	s.pool.Close()
	req := httptest.NewRequest("GET", "/whoami", nil)
	for _, c := range jarCookies {
		req.AddCookie(c)
	}
	start := time.Now()
	if u := s2.acc.Identify(req); u.SignedIn() {
		t.Fatalf("Identify = %+v with the database down", u)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Identify took %v", d)
	}
	// The node that already validated the session keeps it from memory.
	if u := s.acc.Identify(req); u.Username != "ada" {
		t.Fatalf("cached session lost: %+v", u)
	}
}

func TestConfigIsChecked(t *testing.T) {
	ok := accounts.Config{PublicURL: "https://lastkey.example", GoogleClientID: "id", GoogleClientSecret: "s", SessionKey: make([]byte, 32)}
	if _, err := accounts.New(nil, ok); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*accounts.Config){
		"no URL":          func(c *accounts.Config) { c.PublicURL = "" },
		"URL with a path": func(c *accounts.Config) { c.PublicURL = "https://x.example/game" },
		"no client ID":    func(c *accounts.Config) { c.GoogleClientID = "" },
		"no secret":       func(c *accounts.Config) { c.GoogleClientSecret = "" },
		"short key":       func(c *accounts.Config) { c.SessionKey = make([]byte, 16) },
	} {
		c := ok
		edit(&c)
		if _, err := accounts.New(nil, c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func mustURL(s string) *url.URL {
	u, _ := url.Parse(s)
	return u
}
