package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
	"github.com/coder/websocket"
)

func TestCallerAddr(t *testing.T) {
	cases := []struct {
		name, remote string
		forwarded    []string
		want         string // "" is not limited
	}{
		{"through Caddy", "127.0.0.1:9000", []string{"203.0.113.7"}, "203.0.113.7"},
		{"only the last entry is Caddy's", "127.0.0.1:9000", []string{"1.1.1.1, 203.0.113.7"}, "203.0.113.7"},
		{"in the last header", "[::1]:9000", []string{"1.1.1.1", "203.0.113.7"}, "203.0.113.7"},
		{"a program on this machine", "127.0.0.1:9000", nil, ""},
		{"direct", "203.0.113.7:9000", nil, "203.0.113.7"},
		{"direct, with a forged header", "203.0.113.7:9000", []string{"1.1.1.1"}, "203.0.113.7"},
		{"IPv6 counts by /64", "127.0.0.1:9000", []string{"2001:db8:1:2:3:4:5:6"}, "2001:db8:1:2::"},
		{"IPv4 written as IPv6", "[::ffff:203.0.113.7]:9000", nil, "203.0.113.7"},
		{"unreadable header", "127.0.0.1:9000", []string{"nonsense"}, "127.0.0.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/ws", nil)
		r.RemoteAddr = c.remote
		r.Header["X-Forwarded-For"] = c.forwarded
		var want netip.Addr
		if c.want != "" {
			want = netip.MustParseAddr(c.want)
		}
		if got := callerAddr(r); got != want {
			t.Errorf("%s: %v, want %v", c.name, got, want)
		}
	}
}

func TestRequestLimitIsPerAddressAndRefills(t *testing.T) {
	l := NewLimits(LimitConfig{Requests: Rate{Every: time.Second, Burst: 3}})
	now := time.Now()
	l.now = func() time.Time { return now }
	h := l.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	ask := func(ip, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = ip + ":9000"
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Code
	}

	for i, path := range []string{"/ws", "/api/me", "/auth/google/login"} {
		if code := ask("203.0.113.7", path); code != 200 {
			t.Fatalf("request %d: %d", i+1, code)
		}
	}
	if code := ask("203.0.113.7", "/api/me"); code != http.StatusTooManyRequests {
		t.Errorf("over the burst: %d, want 429", code)
	}
	if code := ask("203.0.113.7", "/leaderboard"); code != 200 {
		t.Errorf("a page: %d, want 200", code)
	}
	if code := ask("203.0.113.8", "/api/me"); code != 200 {
		t.Errorf("another address: %d, want 200", code)
	}
	now = now.Add(time.Second)
	if a, b := ask("203.0.113.7", "/api/me"), ask("203.0.113.7", "/api/me"); a != 200 || b != http.StatusTooManyRequests {
		t.Errorf("a second later: %d then %d, want one more allowed", a, b)
	}
	var m strings.Builder
	if l.WriteMetrics(&m); !strings.Contains(m.String(), `{limit="requests"} 2`) {
		t.Errorf("metrics:\n%s", m.String())
	}
}

func TestQuietAddressesAreForgotten(t *testing.T) {
	l := NewLimits(DefaultLimits())
	now := time.Now()
	l.now = func() time.Time { return now }
	quiet, connected := netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("203.0.113.2")
	l.request(quiet)
	disconnect, _ := l.connect(connected)

	now = now.Add(2 * sweepEvery)
	l.request(netip.MustParseAddr("203.0.113.3"))
	if l.callers[quiet] != nil || l.callers[connected] == nil {
		t.Errorf("kept %v, want the connected address and not the quiet one", l.callers)
	}
	disconnect()
	now = now.Add(2 * sweepEvery)
	l.request(quiet)
	if l.callers[connected] != nil {
		t.Error("an address is kept after it disconnected")
	}
}

// limitedServer serves /ws with cfg; dialFrom connects as Caddy would for a
// player at ip.
func limitedServer(t *testing.T, cfg LimitConfig) (dialFrom func(ip string) *websocket.Conn) {
	s := &Server{Hub: game.NewHub(game.DefaultConfig()), Limits: NewLimits(cfg)}
	srv := httptest.NewServer(http.HandlerFunc(s.HandleWS))
	t.Cleanup(srv.Close)
	return func(ip string) *websocket.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{HTTPHeader: http.Header{"X-Forwarded-For": {ip}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		return conn
	}
}

func TestTooManyConnectionsFromOneAddress(t *testing.T) {
	dialFrom := limitedServer(t, LimitConfig{Connections: 1, Joins: Rate{time.Second, 100}})
	works := func(conn *websocket.Conn) error {
		send(t, conn, protocol.Join{Mode: protocol.ModeCreate}.Encode())
		_, err := next(t, conn, protocol.SWelcome)
		return err
	}
	first := dialFrom("203.0.113.7")
	if err := works(first); err != nil {
		t.Fatal(err)
	}
	_, err := next(t, dialFrom("203.0.113.7"), 0xff)
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != protocol.CloseKicked || ce.Reason != msgTooManyConnections {
		t.Fatalf("second connection: %v, want closed with a reason", err)
	}
	if err := works(dialFrom("203.0.113.8")); err != nil {
		t.Errorf("another address: %v", err)
	}

	// Leaving frees the place, once the server notices.
	first.CloseNow()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn := dialFrom("203.0.113.7")
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, _, err := conn.Read(ctx) // a refused connection closes at once; an open one is silent
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still refused after the first left: %v", err)
		}
	}
}

func TestTooManyJoins(t *testing.T) {
	dialFrom := limitedServer(t, LimitConfig{Connections: 10, Joins: Rate{time.Hour, 2}})
	conn := dialFrom("203.0.113.7")
	for range 2 {
		send(t, conn, protocol.Join{Mode: protocol.ModeCreate}.Encode())
		if _, err := next(t, conn, protocol.SWelcome); err != nil {
			t.Fatal(err)
		}
	}
	again := dialFrom("203.0.113.7") // a new connection is no way around it
	send(t, again, protocol.Join{Mode: protocol.ModeCreate}.Encode())
	frame, err := next(t, again, protocol.SError)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := protocol.DecodeError(frame); string(msg) != msgTooManyJoins {
		t.Errorf("error = %q", msg)
	}
}
