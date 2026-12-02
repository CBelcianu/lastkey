// Package protocol defines the binary wire format between clients and game
// nodes. Every message is one WebSocket binary frame whose first byte is the
// message type. Integers are little-endian. Strings are length-prefixed UTF-8
// (str8: u8 length, str16: u16 length).
//
// Keep this file in sync with web/src/lib/protocol.ts.
package protocol

import "encoding/binary"

// Client -> server.
const (
	// Join: [u8 mode][str8 name][str8 code]
	CJoin byte = 0x01
	// Keys: [u8 n] then n x ([u16 dtMs][u8 char]). char 0x08 is backspace.
	// dtMs is the client-measured gap since the previous key, kept for
	// timing-based anti-cheat.
	CKeys byte = 0x02
	// Start: host asks to start a private lobby. No payload.
	CStart byte = 0x03
	// Ping: [u32 nonce]
	CPing byte = 0x04
)

// Join modes.
const (
	ModeQuick  byte = 0
	ModeCreate byte = 1
	ModeJoin   byte = 2
)

// Server -> client.
const (
	// Welcome: [u8 yourId][str8 code][u8 maxPlayers]
	SWelcome byte = 0x81
	// Lobby: [u8 hostId][u8 n] then n x ([u8 id][str8 name][u8 alive])
	SLobby byte = 0x82
	// RoundStart: [u8 round][u16 countdownMs][u16 durationMs][str16 text]
	SRoundStart byte = 0x83
	// Progress: [u8 round][u16 elapsedMs][u8 n] then n x ([u8 id][u16 progress][u16 wpm])
	SProgress byte = 0x84
	// RoundEnd: [u8 round][u8 n] then n x ([u8 id][u16 progress][u16 wpm][u8 eliminated])
	SRoundEnd byte = 0x85
	// GameOver: [u8 n] then n x [u8 id], first place first.
	SGameOver byte = 0x86
	// Error: [str8 message]
	SError byte = 0x87
	// Pong: [u32 nonce]
	SPong byte = 0x88
	// Disqualified: [u8 reason] (see anticheat.Reason). Sent only to the
	// player who was disqualified; everyone else sees them eliminated.
	SDisqualified byte = 0x89
)

// Backspace is the char value for a deleted character in a Keys batch.
const Backspace byte = 0x08

// MaxKeysPerBatch bounds a single Keys message.
const MaxKeysPerBatch = 64

// Key is one keystroke from a Keys batch.
type Key struct {
	DtMs uint16
	Char byte
}

// Writer appends encoded values to a byte slice.
type Writer struct{ B []byte }

func NewWriter(msgType byte, sizeHint int) *Writer {
	b := make([]byte, 1, sizeHint)
	b[0] = msgType
	return &Writer{B: b}
}

func (w *Writer) U8(v uint8)   { w.B = append(w.B, v) }
func (w *Writer) U16(v uint16) { w.B = binary.LittleEndian.AppendUint16(w.B, v) }
func (w *Writer) U32(v uint32) { w.B = binary.LittleEndian.AppendUint32(w.B, v) }

func (w *Writer) Str8(s string) {
	if len(s) > 255 {
		s = s[:255]
	}
	w.B = append(w.B, byte(len(s)))
	w.B = append(w.B, s...)
}

func (w *Writer) Str16(s []byte) {
	if len(s) > 65535 {
		s = s[:65535]
	}
	w.U16(uint16(len(s)))
	w.B = append(w.B, s...)
}

// Reader decodes values from a byte slice. After any short read, Ok reports
// false and every later read returns zero values.
type Reader struct {
	b   []byte
	bad bool
}

func NewReader(b []byte) *Reader { return &Reader{b: b} }

func (r *Reader) Ok() bool { return !r.bad }

func (r *Reader) take(n int) []byte {
	if r.bad || len(r.b) < n {
		r.bad = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *Reader) U8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *Reader) U16() uint16 {
	if b := r.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *Reader) U32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *Reader) Str8() string {
	n := int(r.U8())
	if b := r.take(n); b != nil {
		return string(b)
	}
	return ""
}

func (r *Reader) Str16() string {
	n := int(r.U16())
	if b := r.take(n); b != nil {
		return string(b)
	}
	return ""
}

// DecodeKeys parses the payload of a Keys message (after the type byte).
func DecodeKeys(r *Reader) ([]Key, bool) {
	n := int(r.U8())
	if n > MaxKeysPerBatch {
		return nil, false
	}
	keys := make([]Key, n)
	for i := range keys {
		keys[i].DtMs = r.U16()
		keys[i].Char = r.U8()
	}
	return keys, r.Ok()
}

// Simple fixed messages.

func Error(msg string) []byte {
	w := NewWriter(SError, 2+len(msg))
	w.Str8(msg)
	return w.B
}

func Disqualified(reason uint8) []byte { return []byte{SDisqualified, reason} }

func Pong(nonce uint32) []byte {
	w := NewWriter(SPong, 5)
	w.U32(nonce)
	return w.B
}
