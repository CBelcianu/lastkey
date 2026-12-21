// Package rating holds the rating math for every game mode, and nothing
// else: no database, no HTTP.
//
// Each game mode registers itself with a Model (see Register). Everything
// outside a mode works through Lookup and the Model interface, so adding a
// mode adds a registration and changes no shared code. A model's per-player
// state is opaque JSON that only the model reads; callers store it as is and
// use Score and Display for anything they show or sort.
package rating

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Model is a rating system. It owns the shape of its own state, so models
// with different parameters (OpenSkill: mu and sigma; Glicko-2: rating,
// deviation and volatility) fit the same storage.
type Model interface {
	// Initial is the state of a player with no games in this mode.
	Initial() State

	// Update takes one finished game's players and returns their new
	// states, in the same order. Rank 1 is the winner, a larger rank is a
	// worse finish, and equal ranks are ties; only the order of ranks
	// matters. The only error is a stored state the model can't decode.
	Update(standings []Standing) ([]State, error)

	// Score is the number leaderboards sort by, highest first. It is
	// conservative, so a lucky new player doesn't top the board.
	//
	// Score and Display are computed when a rating is written, from a state
	// that Initial or Update just returned, so they never see a bad state.
	Score(s State) float64

	// Display is the rating players see, and whether it is still
	// provisional after this many rated games in the mode.
	Display(s State, games int) (value int, provisional bool)
}

// State is a model's per-player data, as JSON the model encodes and decodes
// itself. Storage and the API never look inside.
type State json.RawMessage

// MarshalJSON and UnmarshalJSON let a State sit inside other JSON as is.
func (s State) MarshalJSON() ([]byte, error)  { return json.RawMessage(s).MarshalJSON() }
func (s *State) UnmarshalJSON(b []byte) error { return (*json.RawMessage)(s).UnmarshalJSON(b) }

// Standing is one player's state going into a game and where they finished.
type Standing struct {
	State State
	Rank  int // 1 is the winner; equal ranks tie
}

// Mode describes a game mode to the rating system.
type Mode struct {
	ID              string // "royale"; short, stable, stored in the database
	Name            string // "Battle royale", for the UI
	Model           Model
	MinRatedPlayers int // a game needs this many signed-in players to be rated

	// MaxRepeats limits how many games among the same signed-in players are
	// rated per day, against trading wins. 0 is no limit.
	MaxRepeats int

	Order int // where the mode is listed, lowest first
}

var registry struct {
	sync.RWMutex
	modes map[string]Mode
}

// Register adds a game mode. Call it from the mode's init function. It
// panics on a programming error: a missing or malformed ID, a duplicate ID,
// no model, or MinRatedPlayers below 2.
func Register(m Mode) {
	if !validID(m.ID) {
		panic(fmt.Sprintf("rating: mode ID %q must be 1 to 16 lowercase letters, digits or '-'", m.ID))
	}
	if m.Model == nil {
		panic(fmt.Sprintf("rating: mode %q has no model", m.ID))
	}
	if m.MinRatedPlayers < 2 {
		panic(fmt.Sprintf("rating: mode %q: MinRatedPlayers must be at least 2", m.ID))
	}
	registry.Lock()
	defer registry.Unlock()
	if registry.modes == nil {
		registry.modes = make(map[string]Mode)
	}
	if _, dup := registry.modes[m.ID]; dup {
		panic(fmt.Sprintf("rating: mode %q registered twice", m.ID))
	}
	registry.modes[m.ID] = m
}

// Lookup returns the mode with the given ID.
func Lookup(id string) (Mode, bool) {
	registry.RLock()
	defer registry.RUnlock()
	m, ok := registry.modes[id]
	return m, ok
}

// All returns every registered mode, in their Order, then by ID.
func All() []Mode {
	registry.RLock()
	defer registry.RUnlock()
	out := make([]Mode, 0, len(registry.modes))
	for _, m := range registry.modes {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Mode) int { return cmp.Or(cmp.Compare(a.Order, b.Order), strings.Compare(a.ID, b.ID)) })
	return out
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 16 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}
