package game

import "sync"

// OutboxSize is how many messages may queue for one client before it is
// considered too slow and disconnected. A room never blocks on a client.
const OutboxSize = 256

// Client is one connected player as seen by a room. The transport (WebSocket
// writer goroutine) drains Out and stops when Done is closed.
type Client struct {
	Out  chan []byte
	Done chan struct{}

	// UserID is the signed-in user playing on this connection, or 0 for a
	// guest. Set it before the client joins a room.
	UserID int64

	once       sync.Once
	kickReason string // set once, before Done closes
	moved      bool   // likewise
}

func NewClient() *Client {
	return &Client{
		Out:  make(chan []byte, OutboxSize),
		Done: make(chan struct{}),
	}
}

// Send queues msg without blocking. A client whose outbox is full is closed:
// one slow connection must never stall a room.
func (c *Client) Send(msg []byte) {
	select {
	case <-c.Done:
	case c.Out <- msg:
		stats.MsgsOut.Add(1)
		stats.BytesOut.Add(uint64(len(msg)))
	default:
		stats.SlowKicks.Add(1)
		c.Close()
	}
}

// Close marks the client as gone. Safe to call more than once.
func (c *Client) Close() { c.once.Do(func() { close(c.Done) }) }

// Kick closes the client with a reason for the player, unless it is
// already closed.
func (c *Client) Kick(reason string) {
	c.once.Do(func() {
		c.kickReason = reason
		close(c.Done)
	})
}

// Move closes the client so that its player connects again, to the node
// that is taking over from this one. Messages already sent still arrive.
func (c *Client) Move() {
	c.once.Do(func() {
		c.moved = true
		close(c.Done)
	})
}

// Moved says whether the client was closed by Move, once Done is closed.
func (c *Client) Moved() bool {
	select {
	case <-c.Done:
		return c.moved
	default:
		return false
	}
}

// KickReason says why the client was kicked, once Done is closed; it is
// empty if the client was closed for any other reason.
func (c *Client) KickReason() string {
	select {
	case <-c.Done:
		return c.kickReason
	default:
		return ""
	}
}
