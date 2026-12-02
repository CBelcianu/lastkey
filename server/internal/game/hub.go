package game

import (
	"math/rand/v2"
	"sync"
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

// QuickRoom returns a quick-play lobby that is accepting players.
func (h *Hub) QuickRoom() *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.quick == nil || !h.quick.accepting.Load() {
		h.quick = h.newRoomLocked(true)
	}
	return h.quick
}

// CreateRoom opens a private lobby; its first player becomes host.
func (h *Hub) CreateRoom() *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.newRoomLocked(false)
}

// FindRoom returns the room with the given code, or nil.
func (h *Hub) FindRoom(code string) *Room {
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
