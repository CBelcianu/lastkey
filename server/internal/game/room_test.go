package game

import (
	"strings"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/anticheat"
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
				switch protocol.TypeOf(msg) {
				case protocol.SRoundStart:
					start, _ := protocol.DecodeRoundStart(msg)
					if skill > 0 {
						room.Keys(c, typeChars(start.Text, skill))
					}
				case protocol.SGameOver:
					over, _ := protocol.DecodeGameOver(msg)
					result <- over.Order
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

	room := hub.quickRoom(hub.cfg)
	for i := 0; i < 5; i++ {
		c := NewClient()
		c.UserID = int64(100 + i)
		bot(t, room, c, i*5, results) // player i types i*5 chars per round
		if id, err := room.Join(c, Entrant{Name: string(rune('a' + i)), Touch: i == 4}); err != nil || id != uint8(i) {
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
	if gotResult.Placements[0].Name != "e" || gotResult.Placements[4].Name != "a" {
		t.Fatalf("result placements = %v", gotResult.Placements)
	}
	if p := gotResult.Placements[0]; p.UserID != 104 {
		t.Fatalf("winner's user ID = %d, want 104", p.UserID)
	}
	if gotResult.Mode != "royale" || !gotResult.Quick || gotResult.GameID == (GameID{}) || gotResult.EndedAt.IsZero() {
		t.Fatalf("result = mode %q, quick %v, game %s, ended %v", gotResult.Mode, gotResult.Quick, gotResult.GameID, gotResult.EndedAt)
	}
	// 5 alive -> cut 2 -> 3 -> cut 1 -> 2 -> cut 1 -> winner: 3 rounds.
	if gotResult.Rounds != 3 {
		t.Fatalf("rounds = %d, want 3", gotResult.Rounds)
	}
	// Each player's speed in every round they typed to its end: the winner
	// (20 characters a round, on a phone) in all three, the first out
	// (nothing typed) in the first.
	win, last := gotResult.Placements[0], gotResult.Placements[4]
	if !win.Touch || last.Touch || len(win.Rounds) != 3 || len(last.Rounds) != 1 {
		t.Fatalf("winner: touch %v, %d rounds; last: touch %v, %d rounds", win.Touch, len(win.Rounds), last.Touch, len(last.Rounds))
	}
	for i, r := range win.Rounds {
		if r.Round != i+1 || r.Correct != 20 || r.Accuracy != 10000 || r.Flagged {
			t.Errorf("winner's round %d = %+v", i+1, r)
		}
	}
	if r := last.Rounds[0]; r.Round != 1 || r.Correct != 0 || r.WPM != 0 {
		t.Errorf("last player's round = %+v", r)
	}
	select {
	case <-room.done:
	case <-time.After(2 * time.Second):
		t.Fatal("room did not close after linger")
	}
	if hub.findRoom(room.Code) != nil {
		t.Fatal("closed room still registered in hub")
	}
}

func TestLeavingMidGameEndsItForTheLastPlayer(t *testing.T) {
	cfg := fastConfig(2)
	cfg.RoundDuration = time.Hour
	hub := NewHub(cfg)
	results := make(chan []uint8, 2)
	room := hub.quickRoom(hub.cfg)
	a, b := NewClient(), NewClient()
	bot(t, room, a, 0, results)
	room.Join(a, Entrant{Name: "a"})
	room.Join(b, Entrant{Name: "b"})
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
			if protocol.TypeOf(msg) == typ {
				return msg
			}
		case <-deadline:
			t.Fatalf("no message of type %#x", typ)
		}
	}
}

func TestPrivateRoomReturnsToLobbyForARematch(t *testing.T) {
	hub := NewHub(fastConfig(16))
	room := hub.createRoom(hub.cfg)
	host, guest, quitter := NewClient(), NewClient(), NewClient()
	room.Join(host, Entrant{Name: "host"})
	room.Join(guest, Entrant{Name: "guest"})
	room.Join(quitter, Entrant{Name: "quitter"})
	room.Start(host)
	waitFor(t, host, protocol.SRoundStart)
	room.Leave(quitter)

	waitFor(t, host, protocol.SGameOver)
	// The room reopens: lobby with the two connected players, both alive again.
	lobby, _ := protocol.DecodeLobby(waitFor(t, host, protocol.SLobby))
	if lobby.Host != 0 {
		t.Fatalf("host id = %d, want 0", lobby.Host)
	}
	if len(lobby.Players) != 2 {
		t.Fatalf("lobby has %d players, want 2", len(lobby.Players))
	}
	for _, p := range lobby.Players {
		if !p.Alive {
			t.Fatalf("player %s not reset to alive", p.Name)
		}
	}
	if hub.findRoom(room.Code) != room {
		t.Fatal("private room was closed after the game")
	}

	// A friend can join with the same code, and the host can start again.
	if _, err := room.Join(NewClient(), Entrant{Name: "late"}); err != nil {
		t.Fatalf("join after game: %v", err)
	}
	room.Start(host)
	start, _ := protocol.DecodeRoundStart(waitFor(t, guest, protocol.SRoundStart))
	if start.Round != 1 {
		t.Fatalf("rematch starts at round %d, want 1", start.Round)
	}
}

func TestQuickRoomStopsAcceptingWhenFull(t *testing.T) {
	hub := NewHub(fastConfig(2))
	r1 := hub.quickRoom(hub.cfg)
	r1.Join(NewClient(), Entrant{Name: "a"})
	r1.Join(NewClient(), Entrant{Name: "b"})
	if _, err := r1.Join(NewClient(), Entrant{Name: "c"}); err != ErrStarted {
		t.Fatalf("third join err = %v, want ErrStarted", err)
	}
	if r2 := hub.quickRoom(hub.cfg); r2 == r1 {
		t.Fatal("hub routed to a started room")
	}
}

func TestHubJoinMovesOnFromAFullQuickRoom(t *testing.T) {
	hub := NewHub(fastConfig(2))
	r1, err1 := hub.Join(NewClient(), protocol.ModeQuick, "", Entrant{Name: "a"}, "")
	r2, err2 := hub.Join(NewClient(), protocol.ModeQuick, "", Entrant{Name: "b"}, "")
	if err1 != nil || err2 != nil || r1 != r2 {
		t.Fatalf("first two players: rooms %p %p, errors %v %v", r1, r2, err1, err2)
	}
	// r1 is full and starting; the next player gets a fresh lobby.
	if r3, err := hub.Join(NewClient(), protocol.ModeQuick, "", Entrant{Name: "c"}, ""); err != nil || r3 == r1 {
		t.Fatalf("third player: room %p (full room %p), err %v", r3, r1, err)
	}
}

func TestHubJoinPrivateRoomsByCode(t *testing.T) {
	hub := NewHub(fastConfig(4))
	room, err := hub.Join(NewClient(), protocol.ModeCreate, "", Entrant{Name: "host"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := hub.Join(NewClient(), protocol.ModeJoin, "", Entrant{Name: "guest"}, room.Code); err != nil || got != room {
		t.Fatalf("join by code: room %p, want %p, err %v", got, room, err)
	}
	if _, err := hub.Join(NewClient(), protocol.ModeJoin, "", Entrant{Name: "lost"}, "NOPE"); err != ErrRoomNotFound {
		t.Fatalf("unknown code: err %v, want ErrRoomNotFound", err)
	}
	if _, err := hub.Join(NewClient(), 99, "", Entrant{Name: "x"}, ""); err != ErrBadJoinMode {
		t.Fatalf("bad mode: err %v, want ErrBadJoinMode", err)
	}
}

func TestLobbyShowsWhoIsSignedInTheirRatingAndPhones(t *testing.T) {
	hub := NewHub(fastConfig(4))
	ada := NewClient()
	ada.UserID = 7
	room, err := hub.Join(ada, protocol.ModeCreate, "", Entrant{Name: "ada", Rating: 1612, Provisional: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	guest := NewClient()
	if _, err := room.Join(guest, Entrant{Name: "ada", Touch: true}); err != nil {
		t.Fatal(err)
	}
	lobby, ok := protocol.DecodeLobby(waitFor(t, guest, protocol.SLobby))
	want := []protocol.LobbyPlayer{
		{ID: 0, Name: "ada", Alive: true, SignedIn: true, Rating: 1612, Provisional: true},
		{ID: 1, Name: "ada", Alive: true, Touch: true}, // a guest using the name, on a phone: shown as a guest, unrated
	}
	if !ok || len(lobby.Players) != 2 || lobby.Players[0] != want[0] || lobby.Players[1] != want[1] {
		t.Fatalf("lobby = %+v, want %+v", lobby.Players, want)
	}
}

// newTestRoom returns a room in the running phase without its goroutine,
// for testing scoring directly.
func newTestRoom(text string) (*Room, *player) {
	cfg := DefaultConfig()
	r := &Room{cfg: cfg, quick: true, phase: phaseRunning, text: []byte(text), byClient: map[*Client]*player{},
		roundStart: time.Now().Add(-5 * time.Second)}
	c := NewClient()
	p := &player{c: c, alive: true, connected: true, limit: newKeyLimiter(cfg.KeyRate, cfg.KeyBurst, time.Now()),
		ac: anticheat.NewTracker(&r.cfg.AntiCheat)}
	r.players = []*player{p}
	r.byClient[c] = p
	return r, p
}

func TestFinishingTheTextEndsTheRoundForTheLastTypist(t *testing.T) {
	r, p := newTestRoom("ab")
	r.timer = time.NewTimer(time.Hour)
	r.hub = NewHub(r.cfg)
	r.keys(p.c, []protocol.Key{key('a'), key('b'), key('c')}, time.Now(), time.Now())
	if !p.attempt.finished || p.attempt.correct != 2 {
		t.Fatalf("finished=%v correct=%d", p.attempt.finished, p.attempt.correct)
	}
	if r.phase != phaseOver {
		t.Fatalf("phase = %d, want over (sole player finished)", r.phase)
	}
}

func TestRoomDropsKeysOverTheRateLimit(t *testing.T) {
	r, p := newTestRoom(string(make([]byte, 200)))
	now := p.limit.at
	r.keys(p.c, make([]protocol.Key, 64), now, now)
	if p.attempt.correct != int(r.cfg.KeyBurst) {
		t.Fatalf("accepted %d keys, want burst of %v", p.attempt.correct, r.cfg.KeyBurst)
	}
}

func TestEliminateCount(t *testing.T) {
	for n, want := range map[int]int{1: 0, 2: 1, 4: 1, 5: 2, 8: 2, 9: 3, 16: 4} {
		if got := eliminateCount(n); got != want {
			t.Errorf("eliminateCount(%d) = %d, want %d", n, got, want)
		}
	}
}

// --- anti-cheat in rooms ---

// newManualRoom returns a running quick-play room with n players and no
// goroutine, so tests can feed keys with chosen arrival times.
func newManualRoom(n int) (*Room, []*player, time.Time) {
	cfg := DefaultConfig()
	cfg.KeyRate, cfg.KeyBurst = 1e6, 1e6
	base := time.Unix(1_000_000, 0)
	r := &Room{
		Code: "TEST", quick: true, cfg: cfg, hub: NewHub(cfg), phase: phaseRunning,
		byClient: map[*Client]*player{}, timer: time.NewTimer(time.Hour),
		text: []byte(strings.Repeat("abcd ", 200)), roundStart: base, round: 1,
	}
	ps := make([]*player, n)
	for i := range ps {
		p := &player{id: uint8(i), name: string(rune('a' + i)), c: NewClient(), connected: true, alive: true,
			limit: newKeyLimiter(cfg.KeyRate, cfg.KeyBurst, base)}
		p.ac = anticheat.NewTracker(&r.cfg.AntiCheat)
		r.players = append(r.players, p)
		r.byClient[p.c] = p
		ps[i] = p
	}
	return r, ps, base
}

// typeBatches has p type the room's text from its current position: batches
// of perBatch keys, each key claiming claimMs, one batch every everyMs of
// real time.
func typeBatches(r *Room, p *player, start time.Time, batches, perBatch int, claimMs uint16, everyMs int) time.Time {
	at := start
	for b := 0; b < batches; b++ {
		keys := make([]protocol.Key, perBatch)
		for i := range keys {
			keys[i] = protocol.Key{DtMs: claimMs, Char: r.text[len(p.attempt.input)+i]}
		}
		at = at.Add(time.Duration(everyMs) * time.Millisecond)
		r.keys(p.c, keys, at, at)
		if !p.alive {
			break
		}
	}
	return at
}

// typeHuman has p type n correct characters in one batch (too few to judge).
func typeHuman(r *Room, p *player, n int, at time.Time) {
	keys := make([]protocol.Key, n)
	for i := range keys {
		keys[i] = protocol.Key{DtMs: uint16(90 + 37*(i%5)), Char: r.text[i]}
	}
	r.keys(p.c, keys, at, at)
}

func disqualifiedReason(t *testing.T, c *Client) anticheat.Reason {
	t.Helper()
	for {
		select {
		case msg := <-c.Out:
			if reason, ok := protocol.DecodeDisqualified(msg); ok {
				return anticheat.Reason(reason)
			}
		default:
			return anticheat.ReasonNone
		}
	}
}

func TestMacroIsDisqualifiedAtRoundEndAndCountsTowardTheCut(t *testing.T) {
	r, ps, base := newManualRoom(5)
	cheater := ps[0]
	// The fastest player, but every gap is exactly 100 ms (an honest clock:
	// 6 keys per 600 ms).
	end := typeBatches(r, cheater, base, 12, 6, 100, 600)
	for i, n := range []int{40, 30, 20, 10} {
		typeHuman(r, ps[i+1], n, base.Add(time.Second))
	}
	r.endRound(end)

	if cheater.alive || !cheater.disqualified {
		t.Fatal("macro was not disqualified")
	}
	if got := disqualifiedReason(t, cheater.c); got != anticheat.ReasonCadence {
		t.Fatalf("cheater was told %v, want cadence", got)
	}
	// 5 players means a cut of 2: the cheater plus the slowest honest player.
	if want := []uint8{0, 4}; string(r.eliminated) != string(want) {
		t.Fatalf("eliminated %v, want %v", r.eliminated, want)
	}
	for _, p := range ps[1:4] {
		if !p.alive || len(p.flags) > 0 {
			t.Fatalf("honest player %s: alive=%v flags=%v", p.name, p.alive, p.flags)
		}
	}
}

func TestClockCheaterIsRemovedMidRoundAndSparesHonestPlayers(t *testing.T) {
	r, ps, base := newManualRoom(3)
	cheater := ps[0]
	typeHuman(r, ps[1], 30, base.Add(time.Second))
	typeHuman(r, ps[2], 20, base.Add(time.Second))
	// Claims 120 ms per key, 6 keys per batch (720 ms), but sends a batch
	// every 100 ms: it types 7 times faster than it says.
	end := typeBatches(r, cheater, base, 20, 6, 120, 100)

	if cheater.alive || !cheater.disqualified {
		t.Fatal("clock cheater still in the round")
	}
	if got := disqualifiedReason(t, cheater.c); got != anticheat.ReasonClock {
		t.Fatalf("cheater was told %v, want clock", got)
	}
	if r.phase != phaseRunning {
		t.Fatalf("phase = %d, the round should go on for the two honest players", r.phase)
	}
	r.endRound(end)
	// 3 players would cut 1, but the cheater already took that place.
	if r.aliveCount() != 2 {
		t.Fatalf("%d players alive after the round, want 2", r.aliveCount())
	}
}

func TestResultCarriesAntiCheatFlags(t *testing.T) {
	r, ps, base := newManualRoom(2)
	var got Result
	r.hub.OnResult = func(res Result) { got = res }
	end := typeBatches(r, ps[0], base, 12, 6, 100, 600)
	typeHuman(r, ps[1], 10, base.Add(time.Second))
	r.endRound(end) // the macro is disqualified, so the game is over

	if len(got.Placements) != 2 {
		t.Fatalf("no result reported: %+v", got)
	}
	winner, last := got.Placements[0], got.Placements[1]
	if winner.Name != "b" || winner.Disqualified || len(winner.Flags) != 0 {
		t.Fatalf("winner = %+v", winner)
	}
	if last.Name != "a" || !last.Disqualified || len(last.Flags) != 1 || last.Flags[0].Reason != anticheat.ReasonCadence {
		t.Fatalf("last = %+v", last)
	}
}

func TestSignedInPlayerIsInOneGameAtATime(t *testing.T) {
	hub := NewHub(fastConfig(4))
	room, _ := hub.Join(NewClient(), protocol.ModeQuick, "", Entrant{Name: "guest"}, "")
	first := NewClient()
	first.UserID = 7
	if _, err := hub.Join(first, protocol.ModeQuick, "", Entrant{Name: "ada"}, ""); err != nil {
		t.Fatal(err)
	}

	second := NewClient() // the same account in another tab
	second.UserID = 7
	if got, err := hub.Join(second, protocol.ModeQuick, "", Entrant{Name: "ada"}, ""); err != nil || got != room {
		t.Fatalf("second tab: room %p (want %p), err %v", got, room, err)
	}
	select {
	case <-first.Done:
	default:
		t.Fatal("first tab still connected")
	}
	if got := first.KickReason(); got != ErrPlayingElsewhere.Error() {
		t.Fatalf("kick reason %q", got)
	}
	// The first tab left before the second joined: the account sits in the
	// room once.
	waitFor(t, second, protocol.SWelcome)
	lobby, _ := protocol.DecodeLobby(waitFor(t, second, protocol.SLobby))
	if len(lobby.Players) != 2 || lobby.Players[1].Name != "ada" {
		t.Fatalf("lobby = %+v, want the guest and the second tab", lobby.Players)
	}

	// Guests are never kicked for sharing a room.
	g1, g2 := NewClient(), NewClient()
	hub.Join(g1, protocol.ModeQuick, "", Entrant{Name: "g"}, "")
	hub.Join(g2, protocol.ModeQuick, "", Entrant{Name: "g"}, "")
	if g1.KickReason() != "" || g2.KickReason() != "" {
		t.Fatal("a guest was kicked")
	}
}

func TestLeavingFreesTheAccountToPlayElsewhere(t *testing.T) {
	hub := NewHub(fastConfig(4))
	first := NewClient()
	first.UserID = 7
	room, _ := hub.Join(first, protocol.ModeCreate, "", Entrant{Name: "ada"}, "")
	hub.Leave(first, room)

	second := NewClient()
	second.UserID = 7
	if _, err := hub.Join(second, protocol.ModeQuick, "", Entrant{Name: "ada"}, ""); err != nil {
		t.Fatal(err)
	}
	if first.KickReason() != "" {
		t.Fatal("a connection that had left its game was kicked")
	}
}

func TestSimultaneousJoinsLeaveTheAccountInOneGame(t *testing.T) {
	for range 20 {
		hub := NewHub(fastConfig(16))
		clients := make([]*Client, 6)
		errs := make(chan error, len(clients))
		for i := range clients {
			clients[i] = NewClient()
			clients[i].UserID = 7
			go func(c *Client, mode byte) {
				_, err := hub.Join(c, mode, "", Entrant{Name: "ada"}, "")
				errs <- err
			}(clients[i], []byte{protocol.ModeQuick, protocol.ModeCreate}[i%2])
		}
		joined := 0
		for range clients {
			if <-errs == nil {
				joined++
			}
		}
		connected := 0
		for _, c := range clients {
			if c.KickReason() == "" {
				connected++
			}
		}
		if connected != 1 || joined < 1 {
			t.Fatalf("%d connections left in a game (%d joins succeeded), want 1", connected, joined)
		}
	}
}
