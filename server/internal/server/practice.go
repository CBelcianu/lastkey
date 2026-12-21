package server

import (
	"encoding/json"
	"net/http"

	"github.com/CBelcianu/lastkey/server/internal/game"
)

// PracticeLengths serves GET /api/practice: the practice lengths the game
// offers, in seconds, so the client never keeps a list of its own. It needs
// no database: guests practice even when game history is down.
func PracticeLengths(w http.ResponseWriter, _ *http.Request) {
	b, _ := json.Marshal(struct {
		Lengths []int `json:"lengths"`
	}{game.PracticeLengths})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(b)
}
