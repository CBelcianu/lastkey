package game

import (
	"fmt"
	"io"
	"sync/atomic"
)

// Stats are process-wide counters, exposed on /metrics.
type Stats struct {
	Connections atomic.Int64
	Rooms       atomic.Int64
	GamesPlayed atomic.Uint64
	MsgsIn      atomic.Uint64
	MsgsOut     atomic.Uint64
	BytesOut    atomic.Uint64
	KeysIn      atomic.Uint64
	KeysDropped atomic.Uint64 // over the rate limit
	SlowKicks   atomic.Uint64 // outbox full
}

var stats Stats

// GlobalStats returns the process-wide counters.
func GlobalStats() *Stats { return &stats }

// WriteText writes the counters in Prometheus text format.
func (s *Stats) WriteText(w io.Writer) {
	fmt.Fprintf(w, "lastkey_connections %d\n", s.Connections.Load())
	fmt.Fprintf(w, "lastkey_rooms %d\n", s.Rooms.Load())
	fmt.Fprintf(w, "lastkey_games_played_total %d\n", s.GamesPlayed.Load())
	fmt.Fprintf(w, "lastkey_msgs_in_total %d\n", s.MsgsIn.Load())
	fmt.Fprintf(w, "lastkey_msgs_out_total %d\n", s.MsgsOut.Load())
	fmt.Fprintf(w, "lastkey_bytes_out_total %d\n", s.BytesOut.Load())
	fmt.Fprintf(w, "lastkey_keys_in_total %d\n", s.KeysIn.Load())
	fmt.Fprintf(w, "lastkey_keys_dropped_total %d\n", s.KeysDropped.Load())
	fmt.Fprintf(w, "lastkey_slow_kicks_total %d\n", s.SlowKicks.Load())
}
