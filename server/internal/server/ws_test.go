package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
	"github.com/coder/websocket"
)

// newTestServer serves /ws with a stand-in for sign-in: the X-User header
// ("7:ada") says who is signed in. Signed-in players are rated 1500 + ID.
func newTestServer(t *testing.T) string {
	cfg := game.DefaultConfig()
	cfg.QuickFillWait = time.Hour
	s := &Server{
		Hub: game.NewHub(cfg),
		Identify: func(r *http.Request) (int64, string) {
			id, name, _ := strings.Cut(r.Header.Get("X-User"), ":")
			n, _ := strconv.ParseInt(id, 10, 64)
			return n, name
		},
		Rating: func(ctx context.Context, userID int64, mode string) (int, bool) {
			if mode != "royale" {
				return 0, false
			}
			return 1500 + int(userID), true
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(s.HandleWS))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dial(t *testing.T, url, user string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := http.Header{}
	if user != "" {
		h.Set("X-User", user)
	}
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func send(t *testing.T, conn *websocket.Conn, msg []byte) {
	t.Helper()
	if err := conn.Write(context.Background(), websocket.MessageBinary, msg); err != nil {
		t.Fatal(err)
	}
}

// next reads frames until one of type typ arrives.
func next(t *testing.T, conn *websocket.Conn, typ byte) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return nil, err
		}
		if protocol.TypeOf(msg) == typ {
			return msg, nil
		}
	}
}

func TestLobbyShowsUsernamesRatingsAndPhones(t *testing.T) {
	url := newTestServer(t)
	ada := dial(t, url, "7:ada")
	send(t, ada, protocol.Join{Mode: protocol.ModeCreate, Name: "Not Ada"}.Encode())
	frame, err := next(t, ada, protocol.SWelcome)
	if err != nil {
		t.Fatal(err)
	}
	welcome, _ := protocol.DecodeWelcome(frame)

	guest := dial(t, url, "")
	send(t, guest, protocol.Join{Mode: protocol.ModeJoin, Name: "ada", Code: welcome.Code, Touch: true}.Encode())
	next(t, guest, protocol.SWelcome)
	frame, err = next(t, guest, protocol.SLobby)
	if err != nil {
		t.Fatal(err)
	}
	lobby, _ := protocol.DecodeLobby(frame)
	want := []protocol.LobbyPlayer{
		{ID: 0, Name: "ada", Alive: true, SignedIn: true, Rating: 1507, Provisional: true},
		{ID: 1, Name: "ada", Alive: true, Touch: true}, // joined from a phone
	}
	if len(lobby.Players) != 2 || lobby.Players[0] != want[0] || lobby.Players[1] != want[1] {
		t.Fatalf("lobby = %+v, want %+v", lobby.Players, want)
	}
}

func TestJoiningInAnotherTabClosesTheFirstWithAReason(t *testing.T) {
	url := newTestServer(t)
	first := dial(t, url, "7:ada")
	send(t, first, protocol.Join{Mode: protocol.ModeQuick}.Encode())
	if _, err := next(t, first, protocol.SWelcome); err != nil {
		t.Fatal(err)
	}

	second := dial(t, url, "7:ada")
	send(t, second, protocol.Join{Mode: protocol.ModeQuick}.Encode())
	if _, err := next(t, second, protocol.SWelcome); err != nil {
		t.Fatal(err)
	}

	_, err := next(t, first, 0xff) // read until the connection closes
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != protocol.CloseKicked || ce.Reason != game.ErrPlayingElsewhere.Error() {
		t.Fatalf("first tab closed with %v, want code %d and a reason", err, protocol.CloseKicked)
	}
}

func TestSignedInPlayersPracticeOnTheServer(t *testing.T) {
	url := newTestServer(t)
	ada := dial(t, url, "7:ada")
	send(t, ada, protocol.Join{Mode: protocol.ModePractice, Seconds: 30}.Encode())
	frame, err := next(t, ada, protocol.SPractice)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := protocol.DecodePractice(frame)
	if first.Seconds != 30 || first.Text == "" {
		t.Fatalf("practice = %d s, %q", first.Seconds, first.Text)
	}
	send(t, ada, protocol.Keys{{Char: first.Text[0]}}.Encode())
	send(t, ada, protocol.Ping(9).Encode())
	if _, err := next(t, ada, protocol.SPong); err != nil {
		t.Fatal(err)
	}

	// Restarting is joining again: a new run, on new text.
	send(t, ada, protocol.Join{Mode: protocol.ModePractice, Seconds: 15}.Encode())
	frame, err = next(t, ada, protocol.SPractice)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := protocol.DecodePractice(frame); again.Seconds != 15 || again.Text == first.Text {
		t.Errorf("restarted practice = %d s, same text: %v", again.Seconds, again.Text == first.Text)
	}

	guest := dial(t, url, "")
	send(t, guest, protocol.Join{Mode: protocol.ModePractice, Seconds: 15}.Encode())
	frame, err = next(t, guest, protocol.SError)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := protocol.DecodeError(frame); string(msg) != game.ErrPracticeSignedIn.Error() {
		t.Errorf("guest practice error = %q", msg)
	}
}

func TestPracticeLengthsAreServed(t *testing.T) {
	rr := httptest.NewRecorder()
	PracticeLengths(rr, httptest.NewRequest("GET", "/api/practice", nil))
	if got := strings.TrimSpace(rr.Body.String()); got != `{"lengths":[15,30,60]}` {
		t.Errorf("body = %s", got)
	}
}
