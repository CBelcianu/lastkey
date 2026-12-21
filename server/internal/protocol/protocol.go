// Package protocol defines the binary wire format between clients and game
// nodes. Every message is one WebSocket binary frame whose first byte is the
// message type (see TypeOf). Integers are little-endian. Strings are
// length-prefixed UTF-8 (str8: u8 length, str16: u16 length).
//
// Each message has a Go type with an Encode method that returns a complete
// frame, and a Decode function that parses one. Callers never see the byte
// layout, so a message can change shape here without touching them.
//
// Keep this file in sync with web/src/lib/protocol.ts.
package protocol

import "time"

// Client -> server message types.
const (
	CJoin  byte = 0x01 // Join
	CKeys  byte = 0x02 // Keys
	CStart byte = 0x03 // Start
	CPing  byte = 0x04 // Ping
)

// Server -> client message types.
const (
	SWelcome      byte = 0x81 // Welcome
	SLobby        byte = 0x82 // Lobby
	SRoundStart   byte = 0x83 // RoundStart
	SProgress     byte = 0x84 // Progress
	SRoundEnd     byte = 0x85 // RoundEnd
	SGameOver     byte = 0x86 // GameOver
	SError        byte = 0x87 // Error
	SPong         byte = 0x88 // Pong
	SDisqualified byte = 0x89 // Disqualified
	SPractice     byte = 0x8A // Practice
	SPracticeEnd  byte = 0x8B // PracticeEnd
)

// Join modes.
const (
	ModeQuick  byte = 0
	ModeCreate byte = 1
	ModeJoin   byte = 2

	// ModePractice starts a solo timed run, of Join.Seconds, scored by the
	// server. Only signed-in players practice on the server.
	ModePractice byte = 3
)

// Backspace is the Char of a key that deletes the previous character.
const Backspace byte = 0x08

// MaxKeysPerBatch bounds a single Keys message.
const MaxKeysPerBatch = 64

// TypeOf returns a frame's message type, or 0 for an empty frame.
func TypeOf(frame []byte) byte {
	if len(frame) == 0 {
		return 0
	}
	return frame[0]
}

// payload returns a reader over frame's payload if frame has type typ.
func payload(frame []byte, typ byte) *reader {
	if TypeOf(frame) != typ {
		return &reader{bad: true}
	}
	return &reader{b: frame[1:]}
}

// ---------------------------------------------------------------------------
// Client -> server

// Join asks to enter a room, or to start a practice run.
// Layout: [u8 mode][str8 name][str8 code][u8 flags][u8 seconds][str8 game],
// flags: JoinTouch. Older clients leave out the trailing fields that didn't
// exist yet.
type Join struct {
	Mode    byte // ModeQuick, ModeCreate, ModeJoin or ModePractice
	Name    string
	Code    string // room code, for ModeJoin
	Touch   bool   // the player types on a touch screen's keyboard
	Seconds uint8  // the run's length, for ModePractice
	Game    string // game mode ID, for ModeQuick and ModeCreate; "" is the default
}

// Join flags.
const JoinTouch = 1 << 0

func (m Join) Encode() []byte {
	w := newWriter(CJoin, 7+len(m.Name)+len(m.Code)+len(m.Game))
	w.u8(m.Mode)
	w.str8(m.Name)
	w.str8(m.Code)
	var f uint8
	if m.Touch {
		f |= JoinTouch
	}
	w.u8(f)
	w.u8(m.Seconds)
	w.str8(m.Game)
	return w.b
}

func DecodeJoin(frame []byte) (Join, bool) {
	r := payload(frame, CJoin)
	m := Join{Mode: r.u8(), Name: r.str8(), Code: r.str8()}
	if r.more() {
		m.Touch = r.u8()&JoinTouch != 0
	}
	if r.more() {
		m.Seconds = r.u8()
	}
	if r.more() {
		m.Game = r.str8()
	}
	return m, r.ok()
}

// Key is one keystroke. DtMs is the client-measured gap since the previous
// key, used by the anti-cheat.
type Key struct {
	DtMs uint16
	Char byte // Backspace deletes
}

// Keys is a batch of keystrokes. Layout: [u8 n] n x ([u16 dtMs][u8 char]).
type Keys []Key

func (m Keys) Encode() []byte {
	m = m[:min(len(m), MaxKeysPerBatch)]
	w := newWriter(CKeys, 2+len(m)*3)
	w.u8(uint8(len(m)))
	for _, k := range m {
		w.u16(k.DtMs)
		w.u8(k.Char)
	}
	return w.b
}

// DecodeKeys fails on a batch longer than MaxKeysPerBatch.
func DecodeKeys(frame []byte) (Keys, bool) {
	r := payload(frame, CKeys)
	n := int(r.u8())
	if !r.ok() || n > MaxKeysPerBatch {
		return nil, false
	}
	keys := make(Keys, n)
	for i := range keys {
		keys[i] = Key{DtMs: r.u16(), Char: r.u8()}
	}
	return keys, r.ok()
}

// Start is the host asking to start a private room. No payload.
type Start struct{}

func (Start) Encode() []byte { return []byte{CStart} }

// Ping asks the room to echo Nonce back in a Pong. Layout: [u32 nonce].
type Ping uint32

func (m Ping) Encode() []byte {
	w := newWriter(CPing, 5)
	w.u32(uint32(m))
	return w.b
}

func DecodePing(frame []byte) (Ping, bool) {
	r := payload(frame, CPing)
	return Ping(r.u32()), r.ok()
}

// ---------------------------------------------------------------------------
// Server -> client

// Welcome confirms a join.
// Layout: [u8 yourId][str8 code][u8 maxPlayers][str8 game][u8 roundsToWin].
type Welcome struct {
	You         uint8
	Code        string
	MaxPlayers  uint8
	Game        string // game mode ID, e.g. "royale"
	RoundsToWin uint8  // 0: players are eliminated each round instead
}

func (m Welcome) Encode() []byte {
	w := newWriter(SWelcome, 6+len(m.Code)+len(m.Game))
	w.u8(m.You)
	w.str8(m.Code)
	w.u8(m.MaxPlayers)
	w.str8(m.Game)
	w.u8(m.RoundsToWin)
	return w.b
}

func DecodeWelcome(frame []byte) (Welcome, bool) {
	r := payload(frame, SWelcome)
	m := Welcome{You: r.u8(), Code: r.str8(), MaxPlayers: r.u8(), Game: r.str8(), RoundsToWin: r.u8()}
	return m, r.ok()
}

// CloseKicked is the WebSocket close code when the server ends a connection
// for a reason the player should see (the close reason), such as the same
// account joining a game elsewhere.
const CloseKicked = 4000

// CloseMoved is the WebSocket close code when another server is taking over
// from this one, e.g. for an update: the client should connect again.
const CloseMoved = 4001

// NoHost is Lobby.Host for rooms without a host (quick play).
const NoHost uint8 = 255

// Lobby lists everyone in the room.
// Layout: [u8 hostId][u8 n] n x ([u8 id][str8 name][u8 flags][u16 rating]),
// flags: LobbyAlive | LobbySignedIn | LobbyProvisional | LobbyTouch.
type Lobby struct {
	Host    uint8 // NoHost in quick play
	Players []LobbyPlayer
}

type LobbyPlayer struct {
	ID          uint8
	Name        string // a username for signed-in players, else the name a guest chose
	Alive       bool
	SignedIn    bool
	Provisional bool   // the rating is still settling
	Touch       bool   // types on a touch screen's keyboard
	Rating      uint16 // in the room's mode; 0 shows none
}

// Lobby player flags.
const (
	LobbyAlive       = 1 << 0
	LobbySignedIn    = 1 << 1
	LobbyProvisional = 1 << 2
	LobbyTouch       = 1 << 3
)

func (m Lobby) Encode() []byte {
	w := newWriter(SLobby, 3+len(m.Players)*14)
	w.u8(m.Host)
	w.u8(uint8(len(m.Players)))
	for _, p := range m.Players {
		w.u8(p.ID)
		w.str8(p.Name)
		var f uint8
		if p.Alive {
			f |= LobbyAlive
		}
		if p.SignedIn {
			f |= LobbySignedIn
		}
		if p.Provisional {
			f |= LobbyProvisional
		}
		if p.Touch {
			f |= LobbyTouch
		}
		w.u8(f)
		w.u16(p.Rating)
	}
	return w.b
}

func DecodeLobby(frame []byte) (Lobby, bool) {
	r := payload(frame, SLobby)
	m := Lobby{Host: r.u8()}
	m.Players = make([]LobbyPlayer, r.u8())
	for i := range m.Players {
		p := LobbyPlayer{ID: r.u8(), Name: r.str8()}
		f := r.u8()
		p.Alive, p.SignedIn, p.Provisional = f&LobbyAlive != 0, f&LobbySignedIn != 0, f&LobbyProvisional != 0
		p.Touch = f&LobbyTouch != 0
		p.Rating = r.u16()
		m.Players[i] = p
	}
	return m, r.ok()
}

// RoundStart announces a round and its text. Typing opens after Countdown.
// Layout: [u8 round][u16 countdownMs][u16 durationMs][str16 text].
type RoundStart struct {
	Round     uint8
	Countdown time.Duration // millisecond precision on the wire
	Duration  time.Duration
	Text      string
}

func (m RoundStart) Encode() []byte {
	w := newWriter(SRoundStart, 8+len(m.Text))
	w.u8(m.Round)
	w.ms(m.Countdown)
	w.ms(m.Duration)
	w.str16(m.Text)
	return w.b
}

func DecodeRoundStart(frame []byte) (RoundStart, bool) {
	r := payload(frame, SRoundStart)
	m := RoundStart{Round: r.u8(), Countdown: r.ms(), Duration: r.ms(), Text: r.str16()}
	return m, r.ok()
}

// Progress is the live standing of every player still in the round, sent
// several times a second.
// Layout: [u8 round][u16 elapsedMs][u8 n] n x ([u8 id][u16 progress][u16 wpm]).
type Progress struct {
	Round   uint8
	Elapsed time.Duration // since typing opened; millisecond precision
	Players []PlayerProgress
}

type PlayerProgress struct {
	ID       uint8
	Progress uint16 // correctly typed characters
	WPM      uint16
}

func (m Progress) Encode() []byte {
	w := newWriter(SProgress, 5+len(m.Players)*5)
	w.u8(m.Round)
	w.ms(m.Elapsed)
	w.u8(uint8(len(m.Players)))
	for _, p := range m.Players {
		w.u8(p.ID)
		w.u16(p.Progress)
		w.u16(p.WPM)
	}
	return w.b
}

func DecodeProgress(frame []byte) (Progress, bool) {
	r := payload(frame, SProgress)
	m := Progress{Round: r.u8(), Elapsed: r.ms()}
	m.Players = make([]PlayerProgress, r.u8())
	for i := range m.Players {
		m.Players[i] = PlayerProgress{ID: r.u8(), Progress: r.u16(), WPM: r.u16()}
	}
	return m, r.ok()
}

// RoundEnd is the final standing of a round and who was eliminated.
// Layout: [u8 round][u8 n] n x ([u8 id][u16 progress][u16 wpm][u8 eliminated])
// n x [u8 points]. The points come last because older clients ignore them.
type RoundEnd struct {
	Round   uint8
	Players []RoundResult
}

type RoundResult struct {
	ID         uint8
	Progress   uint16
	WPM        uint16
	Eliminated bool
	Points     uint8 // rounds won so far, in a mode with RoundsToWin
}

func (m RoundEnd) Encode() []byte {
	w := newWriter(SRoundEnd, 3+len(m.Players)*7)
	w.u8(m.Round)
	w.u8(uint8(len(m.Players)))
	for _, p := range m.Players {
		w.u8(p.ID)
		w.u16(p.Progress)
		w.u16(p.WPM)
		w.bool(p.Eliminated)
	}
	for _, p := range m.Players {
		w.u8(p.Points)
	}
	return w.b
}

func DecodeRoundEnd(frame []byte) (RoundEnd, bool) {
	r := payload(frame, SRoundEnd)
	m := RoundEnd{Round: r.u8()}
	m.Players = make([]RoundResult, r.u8())
	for i := range m.Players {
		m.Players[i] = RoundResult{ID: r.u8(), Progress: r.u16(), WPM: r.u16(), Eliminated: r.bool()}
	}
	for i := range m.Players {
		m.Players[i].Points = r.u8()
	}
	return m, r.ok()
}

// GameOver ends a game: its ID (to look the result up later) and mode, and
// player ids by final place, winner first.
// Layout: [16 bytes gameId][str8 mode][u8 n] n x [u8 id].
type GameOver struct {
	ID    [16]byte // a UUID
	Mode  string
	Order []uint8
}

func (m GameOver) Encode() []byte {
	w := newWriter(SGameOver, 19+len(m.Mode)+len(m.Order))
	w.b = append(w.b, m.ID[:]...)
	w.str8(m.Mode)
	w.u8(uint8(len(m.Order)))
	w.b = append(w.b, m.Order...)
	return w.b
}

func DecodeGameOver(frame []byte) (GameOver, bool) {
	r := payload(frame, SGameOver)
	var m GameOver
	copy(m.ID[:], r.take(16))
	m.Mode = r.str8()
	m.Order = make([]uint8, r.u8())
	for i := range m.Order {
		m.Order[i] = r.u8()
	}
	return m, r.ok()
}

// Error is a message to show the player. Layout: [str8 message].
type Error string

func (m Error) Encode() []byte {
	w := newWriter(SError, 2+len(m))
	w.str8(string(m))
	return w.b
}

func DecodeError(frame []byte) (Error, bool) {
	r := payload(frame, SError)
	return Error(r.str8()), r.ok()
}

// Pong echoes a Ping's nonce. Layout: [u32 nonce].
type Pong uint32

func (m Pong) Encode() []byte {
	w := newWriter(SPong, 5)
	w.u32(uint32(m))
	return w.b
}

func DecodePong(frame []byte) (Pong, bool) {
	r := payload(frame, SPong)
	return Pong(r.u32()), r.ok()
}

// Disqualified tells a player the anti-cheat removed them, and why (an
// anticheat.Reason). Only that player receives it; everyone else sees them
// eliminated. Layout: [u8 reason].
type Disqualified uint8

func (m Disqualified) Encode() []byte { return []byte{SDisqualified, uint8(m)} }

func DecodeDisqualified(frame []byte) (Disqualified, bool) {
	r := payload(frame, SDisqualified)
	return Disqualified(r.u8()), r.ok()
}

// Practice starts a practice run on text. Its clock starts with the first
// key the server receives. Layout: [u8 seconds][str16 text].
type Practice struct {
	Seconds uint8
	Text    string
}

func (m Practice) Encode() []byte {
	w := newWriter(SPractice, 4+len(m.Text))
	w.u8(m.Seconds)
	w.str16(m.Text)
	return w.b
}

func DecodePractice(frame []byte) (Practice, bool) {
	r := payload(frame, SPractice)
	m := Practice{Seconds: r.u8(), Text: r.str16()}
	return m, r.ok()
}

// PracticeEnd is a finished practice run's score. A run the anti-cheat
// disqualifies ends with Disqualified instead.
// Layout: [u16 wpm][u16 accuracy][u16 correct][u16 typed].
type PracticeEnd struct {
	WPM      uint16
	Accuracy uint16 // correct keystrokes per 10,000 typed
	Correct  uint16 // length of the correctly typed prefix
	Typed    uint16 // characters typed, not counting backspaces
}

func (m PracticeEnd) Encode() []byte {
	w := newWriter(SPracticeEnd, 8)
	w.u16(m.WPM)
	w.u16(m.Accuracy)
	w.u16(m.Correct)
	w.u16(m.Typed)
	return w.b
}

func DecodePracticeEnd(frame []byte) (PracticeEnd, bool) {
	r := payload(frame, SPracticeEnd)
	m := PracticeEnd{WPM: r.u16(), Accuracy: r.u16(), Correct: r.u16(), Typed: r.u16()}
	return m, r.ok()
}
