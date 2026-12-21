package game

import (
	"errors"
	"testing"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

func fastDuel() Config {
	cfg := fastConfig(2)
	cfg.Mode, cfg.RoundsToWin = "duel", 2
	return cfg
}

// duelHub has battle royale and 1v1, and reports finished games.
func duelHub() (*Hub, chan Result) {
	hub := NewHub(fastConfig(4), fastDuel())
	results := make(chan Result, 4)
	hub.OnResult = func(r Result) { results <- r }
	return hub, results
}

func joinDuel(t *testing.T, hub *Hub) (*Client, *Room) {
	t.Helper()
	c := NewClient()
	room, err := hub.Join(c, protocol.ModeQuick, "duel", Entrant{Name: "p"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return c, room
}

// playRound types the given number of characters for each player in the next
// round and returns the points after it.
func playRound(t *testing.T, room *Room, a, b *Client, typedA, typedB int) (pointsA, pointsB uint8) {
	t.Helper()
	start, _ := protocol.DecodeRoundStart(waitFor(t, a, protocol.SRoundStart))
	waitFor(t, b, protocol.SRoundStart)
	room.Keys(a, typeChars(start.Text, typedA))
	room.Keys(b, typeChars(start.Text, typedB))
	end, ok := protocol.DecodeRoundEnd(waitFor(t, a, protocol.SRoundEnd))
	if !ok || len(end.Players) != 2 {
		t.Fatalf("round end = %+v, %v", end, ok)
	}
	return end.Players[0].Points, end.Players[1].Points
}

func TestDuelIsWonByTwoRounds(t *testing.T) {
	hub, results := duelHub()
	a, room := joinDuel(t, hub)
	welcome, _ := protocol.DecodeWelcome(waitFor(t, a, protocol.SWelcome))
	if welcome.Game != "duel" || welcome.RoundsToWin != 2 || welcome.MaxPlayers != 2 {
		t.Fatalf("welcome = %+v", welcome)
	}
	b, second := joinDuel(t, hub) // starts at once: the fill wait is an hour
	if second != room {
		t.Fatal("the two waiting players weren't paired")
	}

	for i, r := range []struct {
		a, b   int
		pa, pb uint8
	}{{9, 5, 1, 0}, {5, 9, 1, 1}, {5, 9, 1, 2}} {
		if pa, pb := playRound(t, room, a, b, r.a, r.b); pa != r.pa || pb != r.pb {
			t.Fatalf("after round %d: %d-%d, want %d-%d", i+1, pa, pb, r.pa, r.pb)
		}
	}
	over, _ := protocol.DecodeGameOver(waitFor(t, a, protocol.SGameOver))
	if over.Mode != "duel" || len(over.Order) != 2 || over.Order[0] != 1 {
		t.Errorf("game over = %+v, want player 1 first", over)
	}
	res := <-results
	if res.Mode != "duel" || res.Rounds != 3 || len(res.Placements[0].Rounds) != 3 {
		t.Errorf("result = %+v", res)
	}
}

func TestDuelEndsEarlyAtTwoNilOrWhenAPlayerLeaves(t *testing.T) {
	hub, results := duelHub()
	a, room := joinDuel(t, hub)
	b, _ := joinDuel(t, hub)
	playRound(t, room, a, b, 9, 5)
	playRound(t, room, a, b, 9, 5)
	if res := <-results; res.Rounds != 2 {
		t.Errorf("a 2-0 match took %d rounds", res.Rounds)
	}

	a, room = joinDuel(t, hub)
	b, _ = joinDuel(t, hub)
	playRound(t, room, a, b, 9, 5) // a leads
	hub.Leave(a, room)
	over, _ := protocol.DecodeGameOver(waitFor(t, b, protocol.SGameOver))
	if len(over.Order) != 2 || over.Order[0] != 1 {
		t.Errorf("order after the leader left = %v, want the other player first", over.Order)
	}
}

func TestPrivateDuelRematchStartsAtNilNil(t *testing.T) {
	hub, _ := duelHub()
	a, b := NewClient(), NewClient()
	room, err := hub.Join(a, protocol.ModeCreate, "duel", Entrant{Name: "a"}, "")
	if err != nil {
		t.Fatal(err)
	}
	// The code knows its mode; the joiner needn't say.
	if _, err := hub.Join(b, protocol.ModeJoin, "", Entrant{Name: "b"}, room.Code); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Join(NewClient(), protocol.ModeJoin, "", Entrant{}, room.Code); !errors.Is(err, ErrRoomFull) {
		t.Errorf("a third player: %v", err)
	}
	for range 2 {
		room.Start(a)
		playRound(t, room, a, b, 9, 5)
		if pa, pb := playRound(t, room, a, b, 9, 5); pa != 2 || pb != 0 {
			t.Fatalf("score %d-%d, want 2-0", pa, pb)
		}
		waitFor(t, a, protocol.SGameOver)
	}
}

func TestGameModesHaveTheirOwnLobbies(t *testing.T) {
	hub, _ := duelHub()
	_, duel := joinDuel(t, hub)
	royale, err := hub.Join(NewClient(), protocol.ModeQuick, "", Entrant{}, "")
	if err != nil || royale == duel || royale.cfg.Mode != "royale" {
		t.Fatalf("the default mode joined %+v, %v", royale, err)
	}
	if _, err := hub.Join(NewClient(), protocol.ModeQuick, "chess", Entrant{}, ""); !errors.Is(err, ErrNoGameMode) {
		t.Errorf("unknown mode: %v", err)
	}
	if got := hub.ModeOf(protocol.ModeJoin, "", duel.Code); got != "duel" {
		t.Errorf("mode by code = %q", got)
	}
}
