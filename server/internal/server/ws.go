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
			room = s.join(c, m.Mode, cleanName(m.Name), strings.ToUpper(m.Code))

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

// join places c in a room, retrying quick play if the chosen lobby filled up
// in the meantime. It returns nil and sends an error if joining failed.
func (s *Server) join(c *game.Client, mode byte, name, code string) *game.Room {
	for attempt := 0; attempt < 5; attempt++ {
		var room *game.Room
		switch mode {
		case protocol.ModeQuick:
			room = s.Hub.QuickRoom()
		case protocol.ModeCreate:
			room = s.Hub.CreateRoom()
		case protocol.ModeJoin:
			room = s.Hub.FindRoom(code)
			if room == nil {
				c.Send(protocol.Error("room not found").Encode())
				return nil
			}
		default:
			c.Send(protocol.Error("bad join mode").Encode())
			return nil
		}
		_, err := room.Join(c, name)
		if err == nil {
			return room
		}
		if mode != protocol.ModeQuick {
			c.Send(protocol.Error(err.Error()).Encode())
			return nil
		}
	}
	c.Send(protocol.Error("could not find a game, try again").Encode())
	return nil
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
