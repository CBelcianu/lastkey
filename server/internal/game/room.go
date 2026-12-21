package game

import (
	"errors"
	"math/rand/v2"
	"sort"
	"sync/atomic"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/anticheat"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

// Config holds the tunables of a match.
type Config struct {
	Mode           string // game mode ID for ratings and history, e.g. "royale"
	MaxPlayers     int
	MinPlayers     int
	RoundsToWin    int           // first to win this many rounds wins; 0: the slowest are eliminated each round
	QuickFillWait  time.Duration // quick play: how long a lobby waits for more players
	Countdown      time.Duration
	RoundDuration  time.Duration
	Intermission   time.Duration
	GameOverLinger time.Duration // how long a finished room stays open
	Tick           time.Duration // progress broadcast interval
	WordsPerRound  int
	KeyRate        float64 // sustained keys/second allowed (25/s is about 300 WPM)
	KeyBurst       float64
	EarlyKeyGrace  time.Duration // accept keys this long before the round starts (clock skew)
	AntiCheat      anticheat.Config
}

// DefaultConfig is battle royale.
func DefaultConfig() Config {
	return Config{
		Mode:           "royale",
		MaxPlayers:     16,
		MinPlayers:     2,
		QuickFillWait:  10 * time.Second,
		Countdown:      3 * time.Second,
		RoundDuration:  20 * time.Second,
		Intermission:   4 * time.Second,
		GameOverLinger: 30 * time.Second,
		Tick:           100 * time.Millisecond,
		WordsPerRound:  70,
		KeyRate:        25,
		KeyBurst:       40,
		EarlyKeyGrace:  300 * time.Millisecond,
		AntiCheat:      anticheat.DefaultConfig(),
	}
}

// DuelConfig is 1v1: two players, first to win two rounds. A lobby starts
// as soon as it has both.
func DuelConfig() Config {
	cfg := DefaultConfig()
	cfg.Mode = "duel"
	cfg.MaxPlayers = 2
	cfg.RoundsToWin = 2
	return cfg
}

// Result is reported once per finished game, for ratings and history.
type Result struct {
	GameID     GameID
	Mode       string // Config.Mode
	Quick      bool   // quick play; false for a private room
	Code       string
	Rounds     int
	EndedAt    time.Time
	Placements []Placement // first place first
}

// Placement is one player's outcome. Flags lists every anti-cheat finding in
// the game, including review-only ones that did not affect play, so a rating
// worker can skip or audit flagged games.
type Placement struct {
	UserID       int64 // signed-in user, 0 for a guest
	Name         string
	Disqualified bool
	Flags        []anticheat.Flag
	Touch        bool    // typed on a touch screen's keyboard
	Rounds       []Speed // each round the player typed to its end, first round first
}

// Speed is how fast and accurately a player typed in one round or practice
// run, as the server measured it.
type Speed struct {
	Round    int    // the round number; 0 for a practice run
	WPM      uint16 // correct characters ÷ 5 per minute
	Accuracy uint16 // correct keystrokes per 10,000 typed, backspaces not counted
	Correct  int    // length of the correctly typed prefix
	Flagged  bool   // the anti-cheat flagged it for review
}

// Entrant is how a player appears in a room's lobby.
type Entrant struct {
	Name        string // the username of a signed-in player
	Rating      int    // in the room's mode; 0 shows none
	Provisional bool
	Touch       bool // types on a touch screen's keyboard, shown to everyone
}

var (
	ErrRoomClosed = errors.New("room closed")
	ErrStarted    = errors.New("game already started")
	ErrRoomFull   = errors.New("room is full")
)

const (
	noHost          = protocol.NoHost // hostID of quick-play rooms
	maxJoinsPerRoom = 254             // player ids are one byte
)

type phase uint8

const (
	phaseLobby phase = iota
	phaseCountdown
	phaseRunning
	phaseIntermission
	phaseOver
	phaseClosed
)

type evKind uint8

const (
	evJoin evKind = iota
	evLeave
	evKeys
	evStart
	evPing
	evDrain
)

type event struct {
	kind  evKind
	c     *Client
	who   Entrant
	keys  []protocol.Key
	nonce uint32
	at    time.Time // when a key batch arrived, taken before queueing in the inbox
	reply chan joinReply
}

type joinReply struct {
	id  uint8
	err error
}

type player struct {
	id          uint8
	name        string
	rating      uint16
	provisional bool
	touch       bool
	c           *Client
	connected   bool
	alive       bool
	points      int // rounds won this game, with Config.RoundsToWin

	attempt attempt    // this round's typing
	limit   keyLimiter // caps keys per second

	// Anti-cheat: ac judges the current round; flags and disqualified cover
	// the whole game.
	ac           anticheat.Tracker
	flags        []anticheat.Flag
	disqualified bool
	rounds       []Speed // the rounds of this game typed to their end
}

// Room is one match. All match state is owned by the room's goroutine and
// changed only through its inbox, so no locks are needed.
type Room struct {
	Code      string
	quick     bool
	cfg       Config
	hub       *Hub
	inbox     chan event
	done      chan struct{}
	accepting atomic.Bool // quick play: hub may route new players here

	// Owned by run().
	rng        *rand.Rand
	phase      phase
	players    []*player
	byClient   map[*Client]*player
	nextID     uint8
	hostID     uint8
	round      int
	text       []byte
	roundStart time.Time
	roundDQs   int     // players disqualified mid-round, before it was scored
	eliminated []uint8 // in elimination order, worst first
	dirty      bool
	draining   bool // close once the game being played is over
	timer      *time.Timer

	progressRows []protocol.PlayerProgress // scratch for broadcastProgress
}

func newRoom(h *Hub, cfg Config, code string, quick bool) *Room {
	r := &Room{
		Code:     code,
		quick:    quick,
		cfg:      cfg,
		hub:      h,
		inbox:    make(chan event, 1024),
		done:     make(chan struct{}),
		rng:      rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		byClient: make(map[*Client]*player),
		hostID:   noHost,
		timer:    time.NewTimer(time.Hour),
	}
	r.timer.Stop()
	r.accepting.Store(true)
	stats.Rooms.Add(1)
	go r.run()
	return r
}

// --- API used by connection goroutines ---

// Join adds c to the room as who and returns its player id.
func (r *Room) Join(c *Client, who Entrant) (uint8, error) {
	reply := make(chan joinReply, 1)
	if !r.post(event{kind: evJoin, c: c, who: who, reply: reply}) {
		return 0, ErrRoomClosed
	}
	select {
	case rep := <-reply:
		return rep.id, rep.err
	case <-r.done:
		return 0, ErrRoomClosed
	}
}

func (r *Room) Leave(c *Client) { r.post(event{kind: evLeave, c: c}) }
func (r *Room) Keys(c *Client, keys protocol.Keys) {
	r.post(event{kind: evKeys, c: c, keys: keys, at: time.Now()})
}
func (r *Room) Start(c *Client)              { r.post(event{kind: evStart, c: c}) }
func (r *Room) Ping(c *Client, nonce uint32) { r.post(event{kind: evPing, c: c, nonce: nonce}) }

// drain closes the room once no game is being played in it, moving its
// players to the node replacing this one.
func (r *Room) drain() { r.post(event{kind: evDrain}) }

func (r *Room) post(ev event) bool {
	select {
	case r.inbox <- ev:
		return true
	case <-r.done:
		return false
	}
}

// --- room goroutine ---

func (r *Room) run() {
	tick := time.NewTicker(r.cfg.Tick)
	defer func() {
		tick.Stop()
		r.timer.Stop()
		r.accepting.Store(false)
		r.hub.remove(r) // before done closes, so nobody sees a closed room still listed
		stats.Rooms.Add(-1)
		close(r.done)
	}()
	for r.phase != phaseClosed {
		select {
		case ev := <-r.inbox:
			r.handle(ev, time.Now())
		case <-tick.C:
			r.broadcastProgress(time.Now())
		case <-r.timer.C:
			r.onTimer(time.Now())
		}
	}
}

func (r *Room) setTimer(d time.Duration) { r.timer.Reset(d) }

func (r *Room) handle(ev event, now time.Time) {
	switch ev.kind {
	case evJoin:
		id, err := r.join(ev.c, ev.who)
		ev.reply <- joinReply{id, err}
	case evLeave:
		r.leave(ev.c)
	case evKeys:
		r.keys(ev.c, ev.keys, now, ev.at)
	case evStart:
		r.start(ev.c)
	case evPing:
		ev.c.Send(protocol.Pong(ev.nonce).Encode())
	case evDrain:
		r.draining = true
		if r.phase == phaseLobby || r.phase == phaseOver {
			r.moveOut()
		}
	}
}

// moveOut moves everyone to the node replacing this one, and closes the room.
func (r *Room) moveOut() {
	for c := range r.byClient {
		c.Move()
	}
	r.phase = phaseClosed
}

func (r *Room) join(c *Client, who Entrant) (uint8, error) {
	if r.phase != phaseLobby {
		return 0, ErrStarted
	}
	if len(r.players) >= r.cfg.MaxPlayers || int(r.nextID) >= maxJoinsPerRoom {
		return 0, ErrRoomFull
	}
	p := &player{
		id: r.nextID, name: who.Name, c: c, connected: true, alive: true,
		rating: uint16(min(max(who.Rating, 0), 0xffff)), provisional: who.Provisional, touch: who.Touch,
		limit: newKeyLimiter(r.cfg.KeyRate, r.cfg.KeyBurst, time.Now()),
		ac:    anticheat.NewTracker(&r.cfg.AntiCheat),
	}
	r.nextID++
	r.players = append(r.players, p)
	r.byClient[c] = p
	if !r.quick && r.hostID == noHost {
		r.hostID = p.id
	}

	c.Send(protocol.Welcome{
		You: p.id, Code: r.Code, MaxPlayers: uint8(r.cfg.MaxPlayers),
		Game: r.cfg.Mode, RoundsToWin: uint8(r.cfg.RoundsToWin),
	}.Encode())
	r.broadcastLobby()

	if r.quick {
		if len(r.players) >= r.cfg.MaxPlayers {
			r.startGame()
		} else if len(r.players) == 1 {
			r.setTimer(r.cfg.QuickFillWait)
		}
	}
	r.updateAccepting()
	return p.id, nil
}

func (r *Room) leave(c *Client) {
	p := r.byClient[c]
	if p == nil {
		return
	}
	delete(r.byClient, c)
	p.connected = false

	switch r.phase {
	case phaseLobby:
		for i, q := range r.players {
			if q == p {
				r.players = append(r.players[:i], r.players[i+1:]...)
				break
			}
		}
		if p.id == r.hostID {
			r.hostID = noHost
			if len(r.players) > 0 {
				r.hostID = r.players[0].id
			}
		}
		if len(r.players) == 0 {
			r.phase = phaseClosed
			return
		}
		r.broadcastLobby()
		r.updateAccepting()
	case phaseOver:
	default:
		if p.alive {
			p.alive = false
			r.eliminated = append(r.eliminated, p.id)
			r.broadcastLobby()
			if r.aliveCount() <= 1 {
				r.gameOver()
			}
		}
	}
	if len(r.byClient) == 0 {
		r.phase = phaseClosed
	}
}

func (r *Room) start(c *Client) {
	p := r.byClient[c]
	switch {
	case p == nil || r.phase != phaseLobby:
		return
	case r.quick || p.id != r.hostID:
		c.Send(protocol.Error("only the host can start the game").Encode())
	case len(r.players) < r.cfg.MinPlayers:
		c.Send(protocol.Error("not enough players").Encode())
	default:
		r.startGame()
	}
}

func (r *Room) keys(c *Client, keys []protocol.Key, now, arrival time.Time) {
	p := r.byClient[c]
	if p == nil || !p.alive || p.attempt.finished {
		return
	}
	switch r.phase {
	case phaseRunning:
	case phaseCountdown:
		if now.Before(r.roundStart.Add(-r.cfg.EarlyKeyGrace)) {
			return
		}
	default:
		return
	}
	stats.KeysIn.Add(uint64(len(keys)))

	if f := p.ac.Observe(keys, arrival); f != nil {
		r.disqualifyNow(p, *f, now)
		return
	}

	allowed := p.limit.allow(len(keys), now)
	if dropped := len(keys) - allowed; dropped > 0 {
		stats.KeysDropped.Add(uint64(dropped))
		p.ac.Dropped(dropped)
	}
	r.dirty = true
	if p.attempt.typeKeys(r.text, keys[:allowed], now.Sub(r.roundStart)) && r.allAliveFinished() {
		r.endRound(now)
	}
}

func (r *Room) onTimer(now time.Time) {
	switch r.phase {
	case phaseLobby:
		if len(r.players) >= r.cfg.MinPlayers {
			r.startGame()
		} else if len(r.players) > 0 {
			r.setTimer(r.cfg.QuickFillWait)
		}
	case phaseCountdown:
		r.phase = phaseRunning
		r.dirty = true
		r.setTimer(r.cfg.RoundDuration)
	case phaseRunning:
		r.endRound(now)
	case phaseIntermission:
		r.startRound()
	case phaseOver:
		r.phase = phaseClosed
	}
}

func (r *Room) startGame() {
	r.timer.Stop()
	for _, p := range r.players {
		p.flags, p.disqualified, p.rounds, p.points = nil, false, nil, 0
	}
	r.phase = phaseCountdown // leave the lobby before updateAccepting
	r.updateAccepting()
	r.startRound()
}

func (r *Room) startRound() {
	r.round++
	r.text = RandomText(r.cfg.WordsPerRound, r.rng)
	for _, p := range r.players {
		if p.alive {
			p.attempt.reset(len(r.text))
			p.ac.Reset()
		}
	}
	r.roundDQs = 0
	r.phase = phaseCountdown
	r.roundStart = time.Now().Add(r.cfg.Countdown)
	r.dirty = false

	r.broadcast(protocol.RoundStart{
		Round:     uint8(r.round),
		Countdown: r.cfg.Countdown,
		Duration:  r.cfg.RoundDuration,
		Text:      string(r.text),
	}.Encode())
	r.setTimer(r.cfg.Countdown)
}

// eliminateCount is how many players are cut after a round with n alive:
// a quarter of the field (rounded up) while it is large, then one at a time.
func eliminateCount(n int) int {
	switch {
	case n <= 1:
		return 0
	case n <= 4:
		return 1
	default:
		return (n + 3) / 4
	}
}

func (r *Room) endRound(now time.Time) {
	r.timer.Stop()
	alive := r.alivePlayers()

	// Players disqualified this round go out first and count toward the cut,
	// so a cheater in the room does not cost an honest player their place.
	fielded := len(alive) + r.roundDQs
	dqs := r.roundDQs
	contenders := make([]*player, 0, len(alive))
	for _, p := range alive {
		f, dq, reviewed := r.judge(p, now)
		p.rounds = append(p.rounds, Speed{
			Round: r.round, WPM: r.wpm(p, now), Accuracy: p.attempt.accuracy(),
			Correct: p.attempt.correct, Flagged: reviewed,
		})
		if dq {
			r.knockOut(p, f)
			dqs++
		} else {
			contenders = append(contenders, p)
		}
	}
	sort.SliceStable(contenders, func(i, j int) bool { return contenders[i].attempt.beats(&contenders[j].attempt) })
	var k int
	if r.cfg.RoundsToWin == 0 {
		k = max(0, eliminateCount(fielded)-dqs)
	} else if len(contenders) > 0 {
		winner := contenders[0]
		winner.points++
		if winner.points >= r.cfg.RoundsToWin {
			k = len(contenders) - 1 // that decides the game
		}
	}
	for i := len(contenders) - 1; i >= len(contenders)-k; i-- {
		contenders[i].alive = false
		r.eliminated = append(r.eliminated, contenders[i].id)
	}

	end := protocol.RoundEnd{Round: uint8(r.round), Players: make([]protocol.RoundResult, len(alive))}
	for i, p := range alive {
		end.Players[i] = protocol.RoundResult{
			ID: p.id, Progress: uint16(p.attempt.correct), WPM: r.wpm(p, now), Eliminated: !p.alive,
			Points: uint8(p.points),
		}
	}
	r.broadcast(end.Encode())
	r.broadcastLobby()

	if r.aliveCount() <= 1 {
		r.gameOver()
		return
	}
	r.phase = phaseIntermission
	r.setTimer(r.cfg.Intermission)
}

func (r *Room) gameOver() {
	r.timer.Stop()
	order := make([]uint8, 0, len(r.players))
	for _, p := range r.players {
		if p.alive {
			order = append(order, p.id)
		}
	}
	for i := len(r.eliminated) - 1; i >= 0; i-- {
		order = append(order, r.eliminated[i])
	}

	now := time.Now()
	gameID := NewGameID(now)
	r.broadcast(protocol.GameOver{ID: gameID, Mode: r.cfg.Mode, Order: order}.Encode())

	stats.GamesPlayed.Add(1)
	if r.hub.OnResult != nil {
		res := Result{
			GameID: gameID, Mode: r.cfg.Mode, Quick: r.quick, Code: r.Code, Rounds: r.round, EndedAt: now,
			Placements: make([]Placement, len(order)),
		}
		for i, id := range order {
			p := r.playerByID(id)
			res.Placements[i] = Placement{
				UserID: p.c.UserID, Name: p.name, Disqualified: p.disqualified, Flags: p.flags,
				Touch: p.touch, Rounds: p.rounds,
			}
		}
		r.hub.OnResult(res)
	}
	if r.draining {
		r.moveOut()
		return
	}
	if !r.quick {
		r.backToLobby()
		return
	}
	r.phase = phaseOver
	r.setTimer(r.cfg.GameOverLinger)
}

// backToLobby reopens a private room after a game, keeping its code and
// everyone still connected, so the host can start a rematch and friends can
// join with the same code.
func (r *Room) backToLobby() {
	kept := r.players[:0]
	for _, p := range r.players {
		if p.connected {
			p.alive = true
			kept = append(kept, p)
		}
	}
	clear(r.players[len(kept):]) // drop references to players who left
	r.players = kept
	if r.playerByID(r.hostID) == nil {
		r.hostID = noHost
		if len(r.players) > 0 {
			r.hostID = r.players[0].id
		}
	}
	r.round = 0
	r.eliminated = r.eliminated[:0]
	r.phase = phaseLobby
	if len(r.players) == 0 {
		r.phase = phaseClosed
		return
	}
	r.broadcastLobby()
}

// --- anti-cheat ---

// judge runs the end-of-round checks on p and records every flag. It
// reports whether p is disqualified (and by which flag), and whether any
// flag was for review only.
func (r *Room) judge(p *player, now time.Time) (dq anticheat.Flag, found, reviewed bool) {
	flags := p.ac.Evaluate(float64(r.wpm(p, now)), p.attempt.correct)
	p.flags = append(p.flags, flags...)
	for _, f := range flags {
		if f.Severity == anticheat.Disqualify && !found {
			dq, found = f, true
		} else if f.Severity == anticheat.Review {
			reviewed = true
			stats.Reviews[f.Reason].Add(1)
		}
	}
	return dq, found, reviewed
}

// disqualifyNow removes p in the middle of a round, for evidence that cannot
// wait for the round to end.
func (r *Room) disqualifyNow(p *player, f anticheat.Flag, now time.Time) {
	p.flags = append(p.flags, f)
	r.roundDQs++
	r.knockOut(p, f)
	r.broadcastLobby()
	switch {
	case r.aliveCount() <= 1:
		r.gameOver()
	case r.allAliveFinished():
		r.endRound(now)
	}
}

// knockOut eliminates a disqualified player and tells them why.
func (r *Room) knockOut(p *player, f anticheat.Flag) {
	p.alive = false
	p.disqualified = true
	r.eliminated = append(r.eliminated, p.id)
	stats.Disqualified[f.Reason].Add(1)
	if p.connected {
		p.c.Send(protocol.Disqualified(f.Reason).Encode())
	}
}

// --- broadcasting ---

func (r *Room) broadcast(msg []byte) {
	for _, p := range r.players {
		if p.connected {
			p.c.Send(msg)
		}
	}
}

func (r *Room) broadcastLobby() {
	lobby := protocol.Lobby{Host: r.hostID, Players: make([]protocol.LobbyPlayer, len(r.players))}
	for i, p := range r.players {
		lobby.Players[i] = protocol.LobbyPlayer{
			ID: p.id, Name: p.name, Alive: p.alive,
			SignedIn: p.c.UserID != 0, Rating: p.rating, Provisional: p.provisional, Touch: p.touch,
		}
	}
	r.broadcast(lobby.Encode())
}

// broadcastProgress sends one combined progress frame per tick, and only when
// something changed. This is the hot path: one encode, N sends.
func (r *Room) broadcastProgress(now time.Time) {
	if r.phase != phaseRunning || !r.dirty {
		return
	}
	r.dirty = false
	rows := r.progressRows[:0] // reused every tick
	for _, p := range r.players {
		if p.alive {
			rows = append(rows, protocol.PlayerProgress{ID: p.id, Progress: uint16(p.attempt.correct), WPM: r.wpm(p, now)})
		}
	}
	r.progressRows = rows
	r.broadcast(protocol.Progress{Round: uint8(r.round), Elapsed: now.Sub(r.roundStart), Players: rows}.Encode())
}

// --- helpers ---

func (r *Room) wpm(p *player, now time.Time) uint16 {
	return p.attempt.wpm(now.Sub(r.roundStart), r.cfg.RoundDuration)
}

func (r *Room) alivePlayers() []*player {
	out := make([]*player, 0, len(r.players))
	for _, p := range r.players {
		if p.alive {
			out = append(out, p)
		}
	}
	return out
}

func (r *Room) aliveCount() int {
	n := 0
	for _, p := range r.players {
		if p.alive {
			n++
		}
	}
	return n
}

func (r *Room) allAliveFinished() bool {
	for _, p := range r.players {
		if p.alive && !p.attempt.finished {
			return false
		}
	}
	return true
}

func (r *Room) playerByID(id uint8) *player {
	for _, p := range r.players {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (r *Room) updateAccepting() {
	r.accepting.Store(r.quick && r.phase == phaseLobby &&
		len(r.players) < r.cfg.MaxPlayers && int(r.nextID) < maxJoinsPerRoom)
}
