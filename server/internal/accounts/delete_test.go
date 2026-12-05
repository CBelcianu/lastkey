package accounts_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
)

// fakeEraser records what account deletion asks of it.
type fakeEraser struct {
	fail       bool
	sawUser    bool // the users row still existed inside the transaction
	erased     []int64
	afterwards []int64
}

func (f *fakeEraser) EraseUser(ctx context.Context, tx pgx.Tx, id int64) error {
	var n int
	tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE id = $1", id).Scan(&n)
	f.sawUser = n == 1
	f.erased = append(f.erased, id)
	if f.fail {
		return errors.New("erase failed")
	}
	return nil
}

func (f *fakeEraser) UserErased(id int64) { f.afterwards = append(f.afterwards, id) }

func count(t *testing.T, s *site, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeletingTheAccount(t *testing.T) {
	er := &fakeEraser{}
	s := newSiteWith(t, er)
	b := s.browser()
	b.signIn("google-ada", nil)
	b.do("POST", "/api/me/username", `{"username":"ada"}`, true)
	id := b.whoami().ID
	other := s.browser() // a second device, also signed in
	other.signIn("google-ada", nil)
	other.whoami() // cached on this node
	s.pool.Exec(ctx, `INSERT INTO ratings (user_id, mode, state, score, display, provisional) VALUES ($1, 'royale', '{}', 0, 1500, true)`, id)

	if code := b.do("DELETE", "/api/me", "", false).StatusCode; code != http.StatusForbidden {
		t.Fatalf("cross-site delete: status %d, want 403", code)
	}
	resp := b.do("DELETE", "/api/me", "", true)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: status %d", resp.StatusCode)
	}
	if c := cookieNamed(resp, "lk_session"); c == nil || c.MaxAge >= 0 {
		t.Fatal("the session cookie was not cleared")
	}
	for _, table := range []string{"users", "sessions", "ratings"} {
		if n := count(t, s, "SELECT count(*) FROM "+table); n != 0 {
			t.Fatalf("%d rows left in %s", n, table)
		}
	}
	if len(er.erased) != 1 || er.erased[0] != id || !er.sawUser || len(er.afterwards) != 1 {
		t.Fatalf("eraser: %+v", er)
	}
	if b.whoami().SignedIn || other.whoami().SignedIn {
		t.Fatal("a device is still signed in on this node")
	}
	if code := b.do("DELETE", "/api/me", "", true).StatusCode; code != http.StatusUnauthorized {
		t.Fatalf("delete when signed out: status %d, want 401", code)
	}

	// Signing in with the same Google account again starts a new account.
	b.signIn("google-ada", nil)
	var m me
	b.getJSON("/api/me", &m)
	if !m.PendingSignup {
		t.Fatalf("after deletion, sign-in = %+v, want a new sign-up", m)
	}
}

func TestAFailedEraseKeepsTheAccount(t *testing.T) {
	s := newSiteWith(t, &fakeEraser{fail: true})
	b := s.browser()
	b.signIn("google-ada", nil)
	b.do("POST", "/api/me/username", `{"username":"ada"}`, true)
	if code := b.do("DELETE", "/api/me", "", true).StatusCode; code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", code)
	}
	if n := count(t, s, "SELECT count(*) FROM users"); n != 1 || !b.whoami().SignedIn {
		t.Fatal("the account changed although deletion failed")
	}
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}
