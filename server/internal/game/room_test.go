package game

import (
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

func fastConfig(maxPlayers int) Config {
	cfg := DefaultConfig()
	cfg.MaxPlayers = maxPlayers
	cfg.QuickFillWait = time.Hour // start only when full
	cfg.Countdown = 10 * time.Millisecond
	cfg.RoundDuration = 80 * time.Millisecond
	cfg.Intermission = 10 * time.Millisecond
	cfg.GameOverLinger = 50 * time.Millisecond
	cfg.Tick = 5 * time.Millisecond
	cfg.WordsPerRound = 20
	// Rounds here last milliseconds, so the real per-second key limit would bite.
	cfg.KeyRate, cfg.KeyBurst = 1e6, 1e6
	return cfg
}

func typeChars(text string, n int) []protocol.Key {
	keys := make([]protocol.Key, n)
	for i := range keys {
		keys[i] = protocol.Key{DtMs: 100, Char: text[i]}
	}
	return keys
}

// bot reads a client's messages. On each round start it types `skill`
// correct characters; it reports the final placements.
func bot(t *testing.T, room *Room, c *Client, skill int, result chan<- []uint8) {
	t.Helper()
	go func() {
		for {
			select {
			case msg := <-c.Out:
				rd := protocol.NewReader(msg[1:])
				switch msg[0] {
				case protocol.SRoundStart:
					rd.U8()
					rd.U16()
					rd.U16()
					text := rd.Str16()
					if skill > 0 {
						room.Keys(c, typeChars(text, skill))
					}
				case protocol.SGameOver:
					n := int(rd.U8())
					order := make([]uint8, n)
					for i := range order {
						order[i] = rd.U8()
					}
					result <- order
					return
				}
			case <-c.Done:
				return
			}
		}
	}()
}

func TestBattleRoyaleEliminatesSlowestUntilOneRemains(t *testing.T) {
	hub := NewHub(fastConfig(5))
	results := make(chan []uint8, 5)
	var gotResult Result
	resultSeen := make(chan struct{})
	hub.OnResult = func(r Result) { gotResult = r; close(resultSeen) }

	room := hub.QuickRoom()
	for i := 0; i < 5; i++ {
		c := NewClient()
		bot(t, room, c, i*5, results) // player i types i*5 chars per round
		if id, err := room.Join(c, string(rune('a'+i))); err != nil || id != uint8(i) {
			t.Fatalf("join %d: id=%d err=%v", i, id, err)
		}
	}

	want := []uint8{4, 3, 2, 1, 0}
	for i := 0; i < 5; i++ {
		select {
		case got := <-results:
			if string(got) != string(want) {
				t.Fatalf("placements = %v, want %v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("game did not finish")
		}
	}
	<-resultSeen
	if gotResult.Placements[0] != "e" || gotResult.Placements[4] != "a" {
		t.Fatalf("result placements = %v", gotResult.Placements)
	}
	// 5 alive -> cut 2 -> 3 -> cut 1 -> 2 -> cut 1 -> winner: 3 rounds.
	if gotResult.Rounds != 3 {
		t.Fatalf("rounds = %d, want 3", gotResult.Rounds)
	}
	select {
	case <-room.done:
	case <-time.After(2 * time.Second):
		t.Fatal("room did not close after linger")
	}
	if hub.FindRoom(room.Code) != nil {
		t.Fatal("closed room still registered in hub")
	}
}

func TestLeavingMidGameEndsItForTheLastPlayer(t *testing.T) {
	cfg := fastConfig(2)
	cfg.RoundDuration = time.Hour
	hub := NewHub(cfg)
	results := make(chan []uint8, 2)
	room := hub.QuickRoom()
	a, b := NewClient(), NewClient()
	bot(t, room, a, 0, results)
	room.Join(a, "a")
	room.Join(b, "b")
	room.Leave(b)

	select {
	case got := <-results:
		if string(got) != string([]uint8{0, 1}) {
			t.Fatalf("placements = %v, want [0 1]", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("game did not end when the opponent left")
	}
}

// waitFor reads c's messages until one of type typ arrives and returns it.
func waitFor(t *testing.T, c *Client, typ byte) []byte {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-c.Out:
			if msg[0] == typ {
				return msg
			}
		case <-deadline:
			t.Fatalf("no message of type %#x", typ)
		}
	}
}

func TestPrivateRoomReturnsToLobbyForARematch(t *testing.T) {
	hub := NewHub(fastConfig(16))
	room := hub.CreateRoom()
	host, guest, quitter := NewClient(), NewClient(), NewClient()
	room.Join(host, "host")
	room.Join(guest, "guest")
	room.Join(quitter, "quitter")
	room.Start(host)
	waitFor(t, host, protocol.SRoundStart)
	room.Leave(quitter)

	waitFor(t, host, protocol.SGameOver)
	// The room reopens: lobby with the two connected players, both alive again.
	lobby := protocol.NewReader(waitFor(t, host, protocol.SLobby)[1:])
	if hostID := lobby.U8(); hostID != 0 {
		t.Fatalf("host id = %d, want 0", hostID)
	}
	if n := lobby.U8(); n != 2 {
		t.Fatalf("lobby has %d players, want 2", n)
	}
	for i := 0; i < 2; i++ {
		lobby.U8()
		lobby.Str8()
		if lobby.U8() != 1 {
			t.Fatal("player not reset to alive")
		}
	}
	if hub.FindRoom(room.Code) != room {
		t.Fatal("private room was closed after the game")
	}

	// A friend can join with the same code, and the host can start again.
	if _, err := room.Join(NewClient(), "late"); err != nil {
		t.Fatalf("join after game: %v", err)
	}
	room.Start(host)
	start := protocol.NewReader(waitFor(t, guest, protocol.SRoundStart)[1:])
	if round := start.U8(); round != 1 {
		t.Fatalf("rematch starts at round %d, want 1", round)
	}
}

func TestQuickRoomStopsAcceptingWhenFull(t *testing.T) {
	hub := NewHub(fastConfig(2))
	r1 := hub.QuickRoom()
	r1.Join(NewClient(), "a")
	r1.Join(NewClient(), "b")
	if _, err := r1.Join(NewClient(), "c"); err != ErrStarted {
		t.Fatalf("third join err = %v, want ErrStarted", err)
	}
	if r2 := hub.QuickRoom(); r2 == r1 {
		t.Fatal("hub routed to a started room")
	}
}

// newTestRoom returns a room in the running phase without its goroutine,
// for testing scoring directly.
func newTestRoom(text string) (*Room, *player) {
	cfg := DefaultConfig()
	r := &Room{cfg: cfg, quick: true, phase: phaseRunning, text: []byte(text), byClient: map[*Client]*player{},
		roundStart: time.Now().Add(-5 * time.Second)}
	c := NewClient()
	p := &player{c: c, alive: true, connected: true, tokens: cfg.KeyBurst, tokensAt: time.Now()}
	r.players = []*player{p}
	r.byClient[c] = p
	return r, p
}

func key(ch byte) protocol.Key { return protocol.Key{DtMs: 100, Char: ch} }

func TestScoringCountsOnlyTheCorrectPrefix(t *testing.T) {
	r, p := newTestRoom("hello world")
	now := time.Now()
	// "hexlo": the x is wrong, so only "he" counts even though "lo" match.
	r.keys(p.c, []protocol.Key{key('h'), key('e'), key('x'), key('l'), key('o')}, now)
	if p.correct != 2 || p.errors != 1 {
		t.Fatalf("correct=%d errors=%d, want 2 and 1", p.correct, p.errors)
	}
	// Backspace back to "he", then fix it.
	bs := key(protocol.Backspace)
	r.keys(p.c, []protocol.Key{bs, bs, bs, key('l'), key('l'), key('o')}, now)
	if p.correct != 5 || string(p.input) != "hello" {
		t.Fatalf("correct=%d input=%q, want 5 and hello", p.correct, p.input)
	}
}

func TestFinishingTheTextEndsTheRoundForTheLastTypist(t *testing.T) {
	r, p := newTestRoom("ab")
	r.timer = time.NewTimer(time.Hour)
	r.hub = NewHub(r.cfg)
	r.keys(p.c, []protocol.Key{key('a'), key('b'), key('c')}, time.Now())
	if !p.finished || p.correct != 2 {
		t.Fatalf("finished=%v correct=%d", p.finished, p.correct)
	}
	if r.phase != phaseOver {
		t.Fatalf("phase = %d, want over (sole player finished)", r.phase)
	}
}

func TestRateLimitDropsKeysBeyondTheBurst(t *testing.T) {
	r, p := newTestRoom(string(make([]byte, 200)))
	keys := make([]protocol.Key, 64)
	now := p.tokensAt
	r.keys(p.c, keys, now)
	if p.correct != int(r.cfg.KeyBurst) {
		t.Fatalf("accepted %d keys, want burst of %v", p.correct, r.cfg.KeyBurst)
	}
	// One second later, KeyRate more tokens are available.
	r.keys(p.c, keys, now.Add(time.Second))
	if want := int(r.cfg.KeyBurst + r.cfg.KeyRate); p.correct != want {
		t.Fatalf("accepted %d keys total, want %d", p.correct, want)
	}
}

func TestEliminateCount(t *testing.T) {
	for n, want := range map[int]int{1: 0, 2: 1, 4: 1, 5: 2, 8: 2, 9: 3, 16: 4} {
		if got := eliminateCount(n); got != want {
			t.Errorf("eliminateCount(%d) = %d, want %d", n, got, want)
		}
	}
}
