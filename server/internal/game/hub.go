package game

import (
	"errors"
	"math/rand/v2"
	"sync"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ" // no I or O
const codeLen = 5

// Hub tracks the rooms on this game node and routes players to them.
// It is only touched when a player joins, never on the per-keystroke path.
type Hub struct {
	cfg Config

	// OnResult, if set, is called from the room goroutine when a game ends.
	// It must not block: hand the result to a queue or channel.
	OnResult func(Result)

	mu    sync.Mutex
	rooms map[string]*Room
	quick *Room // the quick-play lobby currently being filled
}

func NewHub(cfg Config) *Hub {
	return &Hub{cfg: cfg, rooms: make(map[string]*Room)}
}

var (
	ErrRoomNotFound = errors.New("room not found")
	ErrBadJoinMode  = errors.New("bad join mode")
	ErrNoQuickRoom  = errors.New("could not find a game, try again")
)

// quickJoinAttempts bounds retries when quick-play lobbies keep filling up
// between being picked and being joined.
const quickJoinAttempts = 5

// Join places c in a room as who and returns the room. Quick play picks an
// open lobby (opening one if needed); create opens a private room with c as
// host; join enters the private room with the given code. The error's text
// is meant for the player.
func (h *Hub) Join(c *Client, mode byte, who Entrant, code string) (*Room, error) {
	switch mode {
	case protocol.ModeQuick:
		// A lobby can fill or start after quickRoom picks it; pick again.
		for range quickJoinAttempts {
			room := h.quickRoom()
			if _, err := room.Join(c, who); err == nil {
				return room, nil
			}
		}
		return nil, ErrNoQuickRoom
	case protocol.ModeCreate:
		return joinRoom(h.createRoom(), c, who)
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

// quickRoom returns a quick-play lobby that is accepting players.
func (h *Hub) quickRoom() *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.quick == nil || !h.quick.accepting.Load() {
		h.quick = h.newRoomLocked(true)
	}
	return h.quick
}

// createRoom opens a private lobby; its first player becomes host.
func (h *Hub) createRoom() *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.newRoomLocked(false)
}

// findRoom returns the room with the given code, or nil.
func (h *Hub) findRoom(code string) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rooms[code]
}

func (h *Hub) newRoomLocked(quick bool) *Room {
	code := make([]byte, codeLen)
	for {
		for i := range code {
			code[i] = codeAlphabet[rand.IntN(len(codeAlphabet))]
		}
		if _, taken := h.rooms[string(code)]; !taken {
			break
		}
	}
	r := newRoom(h, string(code), quick)
	h.rooms[r.Code] = r
	return r
}

func (h *Hub) remove(r *Room) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[r.Code] == r {
		delete(h.rooms, r.Code)
	}
	if h.quick == r {
		h.quick = nil
	}
}
