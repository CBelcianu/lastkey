package game

import (
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ" // no I or O
const codeLen = 5

// Hub tracks the rooms on this game node and routes players to them.
// It is only touched when a player joins, never on the per-keystroke path.
type Hub struct {
	cfg   Config            // the default game mode
	modes map[string]Config // every game mode, by ID

	// OnResult, if set, is called from the room goroutine when a game ends.
	// It must not block: hand the result to a queue or channel.
	OnResult func(Result)

	// OnPractice, if set, is called when a practice run finishes. It must
	// not block either.
	OnPractice func(PracticeResult)

	mu    sync.Mutex
	rooms map[string]*Room
	quick map[string]*Room // the quick-play lobby being filled, per game mode

	// seats holds where each signed-in user plays on this node, so that
	// they're in one game at a time: two tabs can't play each other.
	seats map[int64]seat

	practices map[*practice]struct{} // the runs that haven't ended
	draining  bool                   // see Drain
}

type seat struct {
	c    *Client
	play Play // nil while c is still joining
}

// NewHub returns a hub for one or more game modes. The first is the default,
// for clients that don't say which they want.
func NewHub(cfg Config, more ...Config) *Hub {
	modes := map[string]Config{cfg.Mode: cfg}
	for _, m := range more {
		modes[m.Mode] = m
	}
	return &Hub{cfg: cfg, modes: modes, rooms: make(map[string]*Room), quick: make(map[string]*Room), seats: make(map[int64]seat), practices: make(map[*practice]struct{})}
}

// ModeOf is the game mode a join with these arguments (see Join) leads to:
// that of the room with the code, or the one asked for.
func (h *Hub) ModeOf(mode byte, gameMode, code string) string {
	if mode == protocol.ModeJoin {
		if room := h.findRoom(code); room != nil {
			return room.cfg.Mode
		}
	}
	if gameMode == "" {
		return h.cfg.Mode
	}
	return gameMode
}

var (
	ErrRoomNotFound = errors.New("room not found")
	ErrBadJoinMode  = errors.New("bad join mode")
	ErrNoGameMode   = errors.New("no such game mode")
	ErrNoQuickRoom  = errors.New("could not find a game, try again")

	// ErrPlayingElsewhere is the reason given to a signed-in player's
	// connection when the same account joins a game on another one.
	ErrPlayingElsewhere = errors.New("you joined a game in another tab or window")

	// ErrMoved refuses a join because another node is taking over from this
	// one. The player should be moved there (Client.Move), not shown it.
	ErrMoved = errors.New("the game was just updated, try again")
)

// quickJoinAttempts bounds retries when quick-play lobbies keep filling up
// between being picked and being joined.
const quickJoinAttempts = 5

// Join places c in a room as who and returns the room. Quick play picks an
// open lobby (opening one if needed); create opens a private room with c as
// host; join enters the private room with the given code. gameMode is what
// quick play and create play, "" for the default. The error's text is meant
// for the player.
//
// A signed-in user plays one game at a time: if their account is in a room
// on another connection, that connection leaves it and is kicked. The
// newest join wins, so a reloaded tab is never locked out by a connection
// the server hasn't yet noticed is dead.
func (h *Hub) Join(c *Client, mode byte, gameMode string, who Entrant, code string) (*Room, error) {
	return seated(h, c, func() (*Room, error) { return h.join(c, mode, gameMode, who, code) })
}

// Practice starts a solo practice run of the given length for c, a
// signed-in player, who then practices instead of playing in any room.
// Lengths are PracticeLengths; touch says c types on a touch screen.
func (h *Hub) Practice(c *Client, seconds int, touch bool) (Play, error) {
	return seated(h, c, func() (Play, error) {
		p, err := newPractice(&h.cfg, c, seconds, touch, h.OnPractice)
		if err != nil {
			return nil, err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.draining {
			return nil, ErrMoved
		}
		h.practices[p] = struct{}{}
		p.onStop = func() { h.practiceEnded(p) }
		return p, nil
	})
}

func (h *Hub) practiceEnded(p *practice) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.practices, p)
}

// Drain hands this node's players over to the node replacing it. From now
// on nobody can join here (ErrMoved). Players waiting in a lobby are moved
// at once; games and practice runs already going are played to their end,
// and their players moved after it.
//
// It returns when nothing is being played any more, or when ctx is done.
func (h *Hub) Drain(ctx context.Context) {
	h.mu.Lock()
	h.draining = true
	rooms := slices.Collect(maps.Values(h.rooms))
	practices := slices.Collect(maps.Keys(h.practices))
	h.mu.Unlock()
	for _, r := range rooms {
		r.drain()
	}
	for _, p := range practices {
		p.drain()
	}

	poll := time.NewTicker(drainPoll)
	defer poll.Stop()
	for !h.idle() {
		select {
		case <-poll.C:
		case <-ctx.Done():
			return
		}
	}
}

const drainPoll = 50 * time.Millisecond

func (h *Hub) idle() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms) == 0 && len(h.practices) == 0
}

func (h *Hub) isDraining() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.draining
}

// seated runs join with c holding its account's seat, so that the account
// plays one game or practice at a time.
func seated[P Play](h *Hub, c *Client, join func() (P, error)) (P, error) {
	var none P
	if h.isDraining() {
		return none, ErrMoved
	}
	h.claimSeat(c)
	play, err := join()
	if err != nil {
		h.freeSeat(c)
		if h.isDraining() {
			err = ErrMoved // it failed because the rooms were closing
		}
		return none, err
	}
	if !h.takeSeat(c, play) {
		// The account joined again on another connection meanwhile.
		play.Leave(c)
		return none, ErrPlayingElsewhere
	}
	return play, nil
}

// Leave takes c out of what it plays (if not nil) and frees its account to
// play elsewhere. Call it when the connection closes.
func (h *Hub) Leave(c *Client, play Play) {
	if play != nil {
		play.Leave(c)
	}
	h.freeSeat(c)
}

// claimSeat makes c its account's connection, taking the account out of
// any game it's playing on another one. The old room hears of the leave
// before c joins anywhere, so the account never sits in a room twice.
func (h *Hub) claimSeat(c *Client) {
	if c.UserID == 0 {
		return
	}
	h.mu.Lock()
	old := h.seats[c.UserID]
	h.seats[c.UserID] = seat{c: c}
	h.mu.Unlock()
	if old.c != nil && old.c != c {
		if old.play != nil {
			old.play.Leave(old.c)
		}
		old.c.Kick(ErrPlayingElsewhere.Error())
	}
}

// takeSeat records c's room, unless another connection has claimed the
// account since c did.
func (h *Hub) takeSeat(c *Client, play Play) bool {
	if c.UserID == 0 {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seats[c.UserID].c != c {
		return false
	}
	h.seats[c.UserID] = seat{c: c, play: play}
	return true
}

func (h *Hub) freeSeat(c *Client) {
	if c.UserID == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seats[c.UserID].c == c {
		delete(h.seats, c.UserID)
	}
}

func (h *Hub) join(c *Client, mode byte, gameMode string, who Entrant, code string) (*Room, error) {
	cfg, ok := h.modes[h.ModeOf(mode, gameMode, code)]
	if !ok {
		return nil, ErrNoGameMode
	}
	switch mode {
	case protocol.ModeQuick:
		// A lobby can fill or start after quickRoom picks it; pick again.
		for range quickJoinAttempts {
			room := h.quickRoom(cfg)
			if room == nil {
				return nil, ErrMoved
			}
			if _, err := room.Join(c, who); err == nil {
				return room, nil
			}
		}
		return nil, ErrNoQuickRoom
	case protocol.ModeCreate:
		room := h.createRoom(cfg)
		if room == nil {
			return nil, ErrMoved
		}
		return joinRoom(room, c, who)
	case protocol.ModeJoin:
		room := h.findRoom(code)
		if room == nil {
			return nil, ErrRoomNotFound
		}
		return joinRoom(room, c, who)
	default:
		return nil, ErrBadJoinMode
	}
}

func joinRoom(room *Room, c *Client, who Entrant) (*Room, error) {
	if _, err := room.Join(c, who); err != nil {
		return nil, err
	}
	return room, nil
}

// quickRoom returns cfg's quick-play lobby that is accepting players, or nil if
// the hub is draining.
func (h *Hub) quickRoom(cfg Config) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining {
		return nil
	}
	room := h.quick[cfg.Mode]
	if room == nil || !room.accepting.Load() {
		room = h.newRoomLocked(cfg, true)
		h.quick[cfg.Mode] = room
	}
	return room
}

// createRoom opens a private lobby; its first player becomes host. It
// returns nil if the hub is draining.
func (h *Hub) createRoom(cfg Config) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining {
		return nil
	}
	return h.newRoomLocked(cfg, false)
}

// findRoom returns the room with the given code, or nil.
func (h *Hub) findRoom(code string) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rooms[code]
}

func (h *Hub) newRoomLocked(cfg Config, quick bool) *Room {
	code := make([]byte, codeLen)
	for {
		for i := range code {
			code[i] = codeAlphabet[rand.IntN(len(codeAlphabet))]
		}
		if _, taken := h.rooms[string(code)]; !taken {
			break
		}
	}
	r := newRoom(h, cfg, string(code), quick)
	h.rooms[r.Code] = r
	return r
}

func (h *Hub) remove(r *Room) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[r.Code] == r {
		delete(h.rooms, r.Code)
	}
	if h.quick[r.cfg.Mode] == r {
		delete(h.quick, r.cfg.Mode)
	}
}
