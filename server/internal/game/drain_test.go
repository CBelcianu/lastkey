package game

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

// drain starts draining hub, and returns a channel that closes once it's done.
func drain(t *testing.T, hub *Hub) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		hub.Drain(ctx)
		if ctx.Err() != nil {
			t.Error("the hub never finished draining")
		}
	}()
	for !hub.isDraining() {
		time.Sleep(time.Millisecond)
	}
	return done
}

func waitMoved(t *testing.T, c *Client) {
	t.Helper()
	select {
	case <-c.Done:
		if !c.Moved() {
			t.Fatal("client closed without being moved")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client was never moved")
	}
}

func joinHub(t *testing.T, hub *Hub, mode byte, code string) (*Client, *Room) {
	t.Helper()
	c := NewClient()
	room, err := hub.Join(c, mode, "", Entrant{Name: "p"}, code)
	if err != nil {
		t.Fatal(err)
	}
	return c, room
}

func TestDrainMovesLobbiesAndRefusesJoins(t *testing.T) {
	hub := NewHub(fastConfig(4))
	quick, _ := joinHub(t, hub, protocol.ModeQuick, "")
	private, room := joinHub(t, hub, protocol.ModeCreate, "")
	<-drain(t, hub)
	waitMoved(t, quick)
	waitMoved(t, private)

	for _, mode := range []byte{protocol.ModeQuick, protocol.ModeCreate, protocol.ModeJoin} {
		if _, err := hub.Join(NewClient(), mode, "", Entrant{}, room.Code); !errors.Is(err, ErrMoved) {
			t.Errorf("join mode %d while draining: %v", mode, err)
		}
	}
	c := NewClient()
	c.UserID = 1
	if _, err := hub.Practice(c, 15, false); !errors.Is(err, ErrMoved) {
		t.Errorf("practice while draining: %v", err)
	}
}

func TestDrainLetsAGameFinishBeforeMovingItsPlayers(t *testing.T) {
	for _, quick := range []bool{true, false} {
		hub := NewHub(fastConfig(3))
		results := make(chan Result, 1)
		hub.OnResult = func(r Result) { results <- r }
		var clients []*Client
		var room *Room
		if quick {
			for range 3 {
				var c *Client
				c, room = joinHub(t, hub, protocol.ModeQuick, "")
				clients = append(clients, c)
			}
		} else {
			var host *Client
			host, room = joinHub(t, hub, protocol.ModeCreate, "")
			clients = append(clients, host)
			for range 2 {
				c, _ := joinHub(t, hub, protocol.ModeJoin, room.Code)
				clients = append(clients, c)
			}
			room.Start(host)
		}
		waitFor(t, clients[0], protocol.SRoundStart)

		done := drain(t, hub)
		waitFor(t, clients[0], protocol.SGameOver) // three players: two rounds
		for _, c := range clients {
			waitMoved(t, c)
		}
		<-done
		if r := <-results; r.Rounds != 2 {
			t.Errorf("quick %v: the game ended after %d rounds, want 2", quick, r.Rounds)
		}
	}
}

func TestDrainGivesUpWhenItsTimeIsUp(t *testing.T) {
	cfg := fastConfig(2)
	cfg.RoundDuration = time.Hour
	hub := NewHub(cfg)
	c, _ := joinHub(t, hub, protocol.ModeQuick, "")
	joinHub(t, hub, protocol.ModeQuick, "")
	waitFor(t, c, protocol.SRoundStart)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	hub.Drain(ctx) // returns, or the test times out
	if c.Moved() {
		t.Error("moved out of a game still being played")
	}
}

func TestDrainLetsAPracticeRunFinish(t *testing.T) {
	hub := NewHub(fastConfig(4))
	runs := reported(hub)
	idle, _, _ := startPractice(t, hub, 1)
	typing, p, text := startPracticeOf(t, hub, 2, testRun)
	p.Keys(typing, typeChars(text, 5))

	done := drain(t, hub)
	waitMoved(t, idle) // it had nothing to lose
	waitFor(t, typing, protocol.SPracticeEnd)
	waitMoved(t, typing)
	<-done
	if r := <-runs; r.UserID != 2 || r.Speed.Correct != 5 {
		t.Errorf("run = %+v", r)
	}
	noneReported(t, runs)
}
