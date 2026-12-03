// Package server connects WebSocket connections to the game hub.
package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
	"github.com/coder/websocket"
)

const (
	readLimit    = 1024
	writeTimeout = 5 * time.Second
	maxNameLen   = 16
)

type Server struct {
	Hub            *game.Hub
	OriginPatterns []string // extra allowed origins, e.g. "localhost:*"
}

// HandleWS upgrades the request and runs the connection until it closes.
// Each connection has one reader (this goroutine) and one writer goroutine.
// Keystroke batches are decoded here, off the room goroutine.
func (s *Server) HandleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  s.OriginPatterns,
		CompressionMode: websocket.CompressionDisabled, // frames are tiny; compression costs CPU and memory
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(readLimit)

	st := game.GlobalStats()
	st.Connections.Add(1)
	defer st.Connections.Add(-1)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	c := game.NewClient()
	defer c.Close()
	go writeLoop(ctx, conn, c)

	var room *game.Room
	defer func() {
		if room != nil {
			room.Leave(c)
		}
	}()

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		st.MsgsIn.Add(1)
		if typ != websocket.MessageBinary || len(data) == 0 {
			continue
		}
		switch protocol.TypeOf(data) {
		case protocol.CJoin:
			m, ok := protocol.DecodeJoin(data)
			if !ok {
				return
			}
			if room != nil {
				room.Leave(c)
				room = nil
			}
			room, err = s.Hub.Join(c, m.Mode, game.Entrant{Name: cleanName(m.Name)}, strings.ToUpper(m.Code))
			if err != nil {
				c.Send(protocol.Error(err.Error()).Encode())
			}

		case protocol.CKeys:
			keys, ok := protocol.DecodeKeys(data)
			if !ok {
				return // malformed: drop the connection
			}
			if room != nil && len(keys) > 0 {
				room.Keys(c, keys)
			}

		case protocol.CStart:
			if room != nil {
				room.Start(c)
			}

		case protocol.CPing:
			nonce, ok := protocol.DecodePing(data)
			if !ok {
				return
			}
			if room != nil {
				room.Ping(c, uint32(nonce)) // round-trips through the room loop, so it measures room latency
			} else {
				c.Send(protocol.Pong(nonce).Encode())
			}

		default:
			return
		}
	}
}

func writeLoop(ctx context.Context, conn *websocket.Conn, c *game.Client) {
	for {
		select {
		case msg := <-c.Out:
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Write(wctx, websocket.MessageBinary, msg)
			cancel()
			if err != nil {
				c.Close()
				conn.CloseNow()
				return
			}
		case <-c.Done:
			// Closed by the room (outbox full) or by the reader on exit.
			conn.CloseNow()
			return
		case <-ctx.Done():
			return
		}
	}
}

func cleanName(s string) string {
	b := make([]byte, 0, maxNameLen)
	for i := 0; i < len(s) && len(b) < maxNameLen; i++ {
		if s[i] >= 0x20 && s[i] < 0x7f {
			b = append(b, s[i])
		}
	}
	name := strings.TrimSpace(string(b))
	if name == "" {
		return "anon"
	}
	return name
}
