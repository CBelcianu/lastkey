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
	MaxPlayers     int
	MinPlayers     int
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

func DefaultConfig() Config {
	return Config{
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

// Result is reported once per finished game, for ratings and history.
type Result struct {
	Code       string
	Rounds     int
	Placements []Placement // first place first
}

// Placement is one player's outcome. Flags lists every anti-cheat finding in
// the game, including review-only ones that did not affect play, so a rating
// worker can skip or audit flagged games.
type Placement struct {
	Name         string
	Disqualified bool
	Flags        []anticheat.Flag
}

var (
	ErrRoomClosed = errors.New("room closed")
	ErrStarted    = errors.New("game already started")
	ErrRoomFull   = errors.New("room is full")
)

const (
	noHost          uint8 = 255 // host id sent for quick-play rooms
	maxJoinsPerRoom       = 254 // player ids are one byte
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
)

type event struct {
	kind  evKind
	c     *Client
	name  string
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
	id        uint8
	name      string
	c         *Client
	connected bool
	alive     bool

	// Current round.
	input      []byte
	correct    int // length of the correctly typed prefix
	errors     int
	finished   bool
	finishedAt time.Duration

	// Key rate limiter (token bucket).
	tokens   float64
	tokensAt time.Time

	// Anti-cheat: ac judges the current round; flags and disqualified cover
	// the whole game.
	ac           anticheat.Tracker
	flags        []anticheat.Flag
	disqualified bool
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
	timer      *time.Timer
}

func newRoom(h *Hub, code string, quick bool) *Room {
	r := &Room{
		Code:     code,
		quick:    quick,
		cfg:      h.cfg,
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

// Join adds c to the room and returns its player id.
func (r *Room) Join(c *Client, name string) (uint8, error) {
	reply := make(chan joinReply, 1)
	if !r.post(event{kind: evJoin, c: c, name: name, reply: reply}) {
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
func (r *Room) Keys(c *Client, keys []protocol.Key) {
	r.post(event{kind: evKeys, c: c, keys: keys, at: time.Now()})
}
func (r *Room) Start(c *Client)              { r.post(event{kind: evStart, c: c}) }
func (r *Room) Ping(c *Client, nonce uint32) { r.post(event{kind: evPing, c: c, nonce: nonce}) }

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
		close(r.done)
		r.hub.remove(r)
		stats.Rooms.Add(-1)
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
		id, err := r.join(ev.c, ev.name)
		ev.reply <- joinReply{id, err}
	case evLeave:
		r.leave(ev.c)
	case evKeys:
		r.keys(ev.c, ev.keys, now, ev.at)
	case evStart:
		r.start(ev.c)
	case evPing:
		ev.c.Send(protocol.Pong(ev.nonce))
	}
}

func (r *Room) join(c *Client, name string) (uint8, error) {
	if r.phase != phaseLobby {
		return 0, ErrStarted
	}
	if len(r.players) >= r.cfg.MaxPlayers || int(r.nextID) >= maxJoinsPerRoom {
		return 0, ErrRoomFull
	}
	p := &player{
		id: r.nextID, name: name, c: c, connected: true, alive: true,
		tokens: r.cfg.KeyBurst, tokensAt: time.Now(),
		ac: anticheat.NewTracker(&r.cfg.AntiCheat),
	}
	r.nextID++
	r.players = append(r.players, p)
	r.byClient[c] = p
	if !r.quick && r.hostID == noHost {
		r.hostID = p.id
	}

	w := protocol.NewWriter(protocol.SWelcome, 16)
	w.U8(p.id)
	w.Str8(r.Code)
	w.U8(uint8(r.cfg.MaxPlayers))
	c.Send(w.B)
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
		c.Send(protocol.Error("only the host can start the game"))
	case len(r.players) < r.cfg.MinPlayers:
		c.Send(protocol.Error("not enough players"))
	default:
		r.startGame()
	}
}

func (r *Room) keys(c *Client, keys []protocol.Key, now, arrival time.Time) {
	p := r.byClient[c]
	if p == nil || !p.alive || p.finished {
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

	p.tokens += now.Sub(p.tokensAt).Seconds() * r.cfg.KeyRate
	if p.tokens > r.cfg.KeyBurst {
		p.tokens = r.cfg.KeyBurst
	}
	p.tokensAt = now

	text := r.text
	dropped := 0
	for _, k := range keys {
		if p.tokens < 1 {
			dropped++
			continue
		}
		p.tokens--
		if k.Char == protocol.Backspace {
			if n := len(p.input); n > 0 {
				p.input = p.input[:n-1]
				if p.correct > n-1 {
					p.correct = n - 1
				}
			}
			continue
		}
		i := len(p.input)
		if i >= len(text) {
			continue
		}
		p.input = append(p.input, k.Char)
		if k.Char != text[i] {
			p.errors++
		} else if p.correct == i {
			p.correct++
		}
	}
	if dropped > 0 {
		stats.KeysDropped.Add(uint64(dropped))
		p.ac.Dropped(dropped)
	}
	r.dirty = true

	if p.correct == len(text) {
		p.finished = true
		p.finishedAt = now.Sub(r.roundStart)
		if r.allAliveFinished() {
			r.endRound(now)
		}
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
		p.flags, p.disqualified = nil, false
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
			if cap(p.input) < len(r.text) {
				p.input = make([]byte, 0, len(r.text))
			}
			p.input = p.input[:0]
			p.correct, p.errors, p.finished, p.finishedAt = 0, 0, false, 0
			p.ac.Reset()
		}
	}
	r.roundDQs = 0
	r.phase = phaseCountdown
	r.roundStart = time.Now().Add(r.cfg.Countdown)
	r.dirty = false

	w := protocol.NewWriter(protocol.SRoundStart, 8+len(r.text))
	w.U8(uint8(r.round))
	w.U16(uint16(r.cfg.Countdown.Milliseconds()))
	w.U16(uint16(r.cfg.RoundDuration.Milliseconds()))
	w.Str16(r.text)
	r.broadcast(w.B)
	r.setTimer(r.cfg.Countdown)
}

// better reports whether a ranks above b in the current round.
func better(a, b *player) bool {
	if a.correct != b.correct {
		return a.correct > b.correct
	}
	if a.finished && b.finished && a.finishedAt != b.finishedAt {
		return a.finishedAt < b.finishedAt
	}
	return a.errors < b.errors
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
	k := eliminateCount(len(alive) + r.roundDQs)
	dqs := r.roundDQs
	contenders := make([]*player, 0, len(alive))
	for _, p := range alive {
		if f, dq := r.judge(p, now); dq {
			r.knockOut(p, f)
			dqs++
		} else {
			contenders = append(contenders, p)
		}
	}
	k = max(0, k-dqs)

	sort.SliceStable(contenders, func(i, j int) bool { return better(contenders[i], contenders[j]) })
	for i := len(contenders) - 1; i >= len(contenders)-k; i-- {
		contenders[i].alive = false
		r.eliminated = append(r.eliminated, contenders[i].id)
	}

	w := protocol.NewWriter(protocol.SRoundEnd, 3+len(alive)*6)
	w.U8(uint8(r.round))
	w.U8(uint8(len(alive)))
	for _, p := range alive {
		w.U8(p.id)
		w.U16(uint16(p.correct))
		w.U16(r.wpm(p, now))
		if p.alive {
			w.U8(0)
		} else {
			w.U8(1)
		}
	}
	r.broadcast(w.B)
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

	w := protocol.NewWriter(protocol.SGameOver, 2+len(order))
	w.U8(uint8(len(order)))
	for _, id := range order {
		w.U8(id)
	}
	r.broadcast(w.B)

	stats.GamesPlayed.Add(1)
	if r.hub.OnResult != nil {
		res := Result{Code: r.Code, Rounds: r.round, Placements: make([]Placement, len(order))}
		for i, id := range order {
			p := r.playerByID(id)
			res.Placements[i] = Placement{Name: p.name, Disqualified: p.disqualified, Flags: p.flags}
		}
		r.hub.OnResult(res)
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

// judge runs the end-of-round checks on p, records every flag, and reports
// whether p is disqualified (and by which flag).
func (r *Room) judge(p *player, now time.Time) (anticheat.Flag, bool) {
	flags := p.ac.Evaluate(float64(r.wpm(p, now)), p.correct)
	p.flags = append(p.flags, flags...)
	var dq anticheat.Flag
	found := false
	for _, f := range flags {
		if f.Severity == anticheat.Disqualify && !found {
			dq, found = f, true
		} else if f.Severity == anticheat.Review {
			stats.Reviews[f.Reason].Add(1)
		}
	}
	return dq, found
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
		p.c.Send(protocol.Disqualified(uint8(f.Reason)))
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
	w := protocol.NewWriter(protocol.SLobby, 3+len(r.players)*12)
	w.U8(r.hostID)
	w.U8(uint8(len(r.players)))
	for _, p := range r.players {
		w.U8(p.id)
		w.Str8(p.name)
		if p.alive {
			w.U8(1)
		} else {
			w.U8(0)
		}
	}
	r.broadcast(w.B)
}

// broadcastProgress sends one combined progress frame per tick, and only when
// something changed. This is the hot path: one encode, N sends.
func (r *Room) broadcastProgress(now time.Time) {
	if r.phase != phaseRunning || !r.dirty {
		return
	}
	r.dirty = false
	n := r.aliveCount()
	w := protocol.NewWriter(protocol.SProgress, 5+n*5)
	w.U8(uint8(r.round))
	w.U16(uint16(now.Sub(r.roundStart).Milliseconds()))
	w.U8(uint8(n))
	for _, p := range r.players {
		if p.alive {
			w.U8(p.id)
			w.U16(uint16(p.correct))
			w.U16(r.wpm(p, now))
		}
	}
	r.broadcast(w.B)
}

// --- helpers ---

func (r *Room) wpm(p *player, now time.Time) uint16 {
	elapsed := now.Sub(r.roundStart)
	if p.finished {
		elapsed = p.finishedAt
	}
	if elapsed > r.cfg.RoundDuration {
		elapsed = r.cfg.RoundDuration
	}
	if elapsed < time.Second {
		return 0
	}
	return uint16(float64(p.correct) / 5 / elapsed.Minutes())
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
		if p.alive && !p.finished {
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
