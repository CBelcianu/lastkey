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
	ratingWait   = time.Second // longest a join waits to show a player's rating
)

type Server struct {
	Hub            *game.Hub
	OriginPatterns []string // extra allowed origins, e.g. "localhost:*"

	// Identify says who is signed in on a request: a user ID and username,
	// or 0 for a guest. It must answer quickly, and never fail. Nil: everyone
	// is a guest.
	Identify func(*http.Request) (userID int64, username string)

	// Rating gives a signed-in player's rating in a mode, to show in the
	// lobby: 0 shows none. It must return by ctx's deadline. Nil: no ratings.
	Rating func(ctx context.Context, userID int64, mode string) (display int, provisional bool)

	// Limits bounds connections and joins per IP address. Nil: no limits.
	Limits *Limits
}

// HandleWS upgrades the request and runs the connection until it closes.
// Each connection has one reader (this goroutine) and one writer goroutine.
// Keystroke batches are decoded here, off the room goroutine.
//
// Signed-in players are identified from the request's session cookie once,
// before the upgrade, and play under their username.
func (s *Server) HandleWS(w http.ResponseWriter, r *http.Request) {
	addr := callerAddr(r)
	disconnect, ok := s.Limits.connect(addr)
	if !ok {
		s.refuse(w, r, msgTooManyConnections)
		return
	}
	defer disconnect()

	c := game.NewClient()
	var username string
	if s.Identify != nil {
		c.UserID, username = s.Identify(r)
	}

	conn, err := s.accept(w, r)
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

	defer c.Close()
	go writeLoop(ctx, conn, c)

	var play game.Play // the room or practice run c is in, if any
	defer func() { s.Hub.Leave(c, play) }()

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
			if play != nil {
				play.Leave(c)
				play = nil
			}
			if !s.Limits.join(addr) {
				c.Send(protocol.Error(msgTooManyJoins).Encode())
				continue
			}
			if play, err = s.join(ctx, c, username, m); err != nil {
				c.Send(protocol.Error(err.Error()).Encode())
			}

		case protocol.CKeys:
			keys, ok := protocol.DecodeKeys(data)
			if !ok {
				return // malformed: drop the connection
			}
			if play != nil && len(keys) > 0 {
				play.Keys(c, keys)
			}

		case protocol.CStart:
			if play != nil {
				play.Start(c)
			}

		case protocol.CPing:
			nonce, ok := protocol.DecodePing(data)
			if !ok {
				return
			}
			if play != nil {
				play.Ping(c, uint32(nonce)) // round-trips through a room's loop, so it measures room latency
			} else {
				c.Send(protocol.Pong(nonce).Encode())
			}

		default:
			return
		}
	}
}

func (s *Server) accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  s.OriginPatterns,
		CompressionMode: websocket.CompressionDisabled, // frames are tiny; compression costs CPU and memory
	})
}

// refuse turns a connection away with a reason the player sees. Browsers
// hide why a WebSocket request failed, so it has to be accepted first.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, reason string) {
	if conn, err := s.accept(w, r); err == nil {
		conn.Close(websocket.StatusCode(protocol.CloseKicked), reason)
	}
}

// join starts what m asks for: a practice run, or a place in a room. The
// result is nil on an error, never a nil room in a non-nil Play.
func (s *Server) join(ctx context.Context, c *game.Client, username string, m protocol.Join) (game.Play, error) {
	if m.Mode == protocol.ModePractice {
		return s.Hub.Practice(c, int(m.Seconds), m.Touch)
	}
	who := s.entrant(ctx, c, username, m.Name)
	who.Touch = m.Touch
	room, err := s.Hub.Join(c, m.Mode, who, strings.ToUpper(m.Code))
	if err != nil {
		return nil, err
	}
	return room, nil
}

// entrant is how c shows in a room: a signed-in player under their
// username, with their rating in the hub's mode; a guest under the name
// they asked for.
func (s *Server) entrant(ctx context.Context, c *game.Client, username, asked string) game.Entrant {
	if c.UserID == 0 {
		return game.Entrant{Name: cleanName(asked)}
	}
	e := game.Entrant{Name: username}
	if s.Rating != nil {
		ctx, cancel := context.WithTimeout(ctx, ratingWait)
		e.Rating, e.Provisional = s.Rating(ctx, c.UserID, s.Hub.Mode())
		cancel()
	}
	return e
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
			// Kicked by the hub, closed by the room (outbox full), or by the
			// reader on exit.
			if reason := c.KickReason(); reason != "" {
				conn.Close(websocket.StatusCode(protocol.CloseKicked), reason)
			} else {
				conn.CloseNow()
			}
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
