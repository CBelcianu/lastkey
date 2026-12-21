package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
	"github.com/coder/websocket"
)

// Players see their game's end, and only then are told to connect again.
func TestDrainingServerMovesPlayersAfterTheirGame(t *testing.T) {
	cfg := game.DefaultConfig()
	cfg.MaxPlayers = 2
	cfg.Countdown, cfg.RoundDuration = 10*time.Millisecond, 200*time.Millisecond
	srv := &Server{Hub: game.NewHub(cfg)}
	ts := httptest.NewServer(http.HandlerFunc(srv.HandleWS))
	t.Cleanup(ts.Close)

	a, b, late := dial(t, ts.URL, ""), dial(t, ts.URL, ""), dial(t, ts.URL, "")
	for _, conn := range []*websocket.Conn{a, b} {
		send(t, conn, protocol.Join{Mode: protocol.ModeQuick, Name: "p"}.Encode())
	}
	if _, err := next(t, a, protocol.SRoundStart); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); srv.Drain(ctx) }()

	for _, conn := range []*websocket.Conn{a, b} {
		if _, err := next(t, conn, protocol.SGameOver); err != nil {
			t.Fatalf("the game was cut off: %v", err)
		}
		wantMoved(t, conn)
	}
	send(t, late, protocol.Join{Mode: protocol.ModeQuick, Name: "p"}.Encode())
	wantMoved(t, late)
	<-done
}

func wantMoved(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	_, err := next(t, conn, 0xff) // read until the connection closes
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != protocol.CloseMoved {
		t.Fatalf("closed with %v, want code %d", err, protocol.CloseMoved)
	}
}
