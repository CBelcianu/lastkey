package protocol

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"
)

// roundTrip encodes m, decodes it with decode, and checks the result is m.
func roundTrip[T any](t *testing.T, m interface{ Encode() []byte }, decode func([]byte) (T, bool)) {
	t.Helper()
	frame := m.Encode()
	got, ok := decode(frame)
	if !ok {
		t.Fatalf("%T: decode failed for % x", m, frame)
	}
	if !reflect.DeepEqual(any(got), m) {
		t.Fatalf("%T: round trip = %+v, want %+v", m, got, m)
	}
	// Every strict prefix is a short read and must fail.
	for n := 1; n < len(frame); n++ {
		if _, ok := decode(frame[:n]); ok {
			t.Fatalf("%T: decoding %d of %d bytes succeeded", m, n, len(frame))
		}
	}
}

func TestMessagesRoundTrip(t *testing.T) {
	roundTrip(t, Keys{{DtMs: 120, Char: 'a'}, {DtMs: 0, Char: Backspace}}, DecodeKeys)
	roundTrip(t, Ping(0xDEADBEEF), DecodePing)
	roundTrip(t, Welcome{You: 3, Code: "XYZWV", MaxPlayers: 2, Game: "duel", RoundsToWin: 2}, DecodeWelcome)
	roundTrip(t, Lobby{Host: NoHost, Players: []LobbyPlayer{
		{ID: 0, Name: "a", Alive: true},
		{ID: 7, Name: "bob", SignedIn: true, Rating: 1500, Provisional: true, Touch: true},
		{ID: 9, Name: "cy", Alive: true, SignedIn: true, Rating: 2104},
	}}, DecodeLobby)
	roundTrip(t, RoundStart{Round: 2, Countdown: 3 * time.Second, Duration: 20 * time.Second, Text: "the quick fox"}, DecodeRoundStart)
	roundTrip(t, Progress{Round: 1, Elapsed: 1234 * time.Millisecond, Players: []PlayerProgress{{0, 40, 87}, {5, 12, 30}}}, DecodeProgress)
	roundTrip(t, RoundEnd{Round: 4, Players: []RoundResult{{1, 300, 120, false, 2}, {2, 10, 9, true, 1}}}, DecodeRoundEnd)
	roundTrip(t, GameOver{ID: [16]byte{1, 2, 3, 15: 9}, Mode: "royale", Order: []uint8{4, 1, 0}}, DecodeGameOver)
	roundTrip(t, Error("room not found"), DecodeError)
	roundTrip(t, Pong(42), DecodePong)
	roundTrip(t, Disqualified(2), DecodeDisqualified)
	roundTrip(t, Practice{Seconds: 30, Text: "the quick fox"}, DecodePractice)
	roundTrip(t, PracticeEnd{WPM: 97, Accuracy: 9650, Correct: 245, Typed: 260}, DecodePracticeEnd)
}

// Join's fields after the code are optional, so it is tested apart from
// the other messages: a Join without them is valid, not truncated.
func TestJoinRoundTripAndOlderClients(t *testing.T) {
	for _, m := range []Join{
		{Mode: ModeJoin, Name: "ada", Code: "ABCDE"},
		{Mode: ModeQuick, Name: "bob", Touch: true},
		{Mode: ModeCreate, Name: "bob", Game: "duel"},
		{Mode: ModePractice, Seconds: 60, Touch: true},
	} {
		got, ok := DecodeJoin(m.Encode())
		if !ok || got != m {
			t.Errorf("round trip of %+v = %+v, %v", m, got, ok)
		}
	}

	// A client from before the flags byte: a join, not on a touch screen.
	old := []byte{CJoin, ModeJoin, 1, 'a', 2, 'X', 'Y'}
	if got, ok := DecodeJoin(old); !ok || got != (Join{Mode: ModeJoin, Name: "a", Code: "XY"}) {
		t.Errorf("join without flags = %+v, %v", got, ok)
	}
	// A client from before the seconds byte.
	if got, ok := DecodeJoin(append(old, JoinTouch)); !ok || got != (Join{Mode: ModeJoin, Name: "a", Code: "XY", Touch: true}) {
		t.Errorf("join without seconds = %+v, %v", got, ok)
	}
	// A client from before the game mode.
	if got, ok := DecodeJoin(append(old, 0, 0)); !ok || got != (Join{Mode: ModeJoin, Name: "a", Code: "XY"}) {
		t.Errorf("join without a game mode = %+v, %v", got, ok)
	}
	// Anything shorter than mode, name and code is truncated.
	for n := 1; n < len(old); n++ {
		if _, ok := DecodeJoin(old[:n]); ok {
			t.Errorf("decoding %d of %d bytes succeeded", n, len(old))
		}
	}
}

// The web client mirrors this layout by hand, so pin it byte for byte.
func TestWireLayout(t *testing.T) {
	cases := []struct {
		name string
		got  []byte
		want []byte
	}{
		{"join", Join{Mode: ModeQuick, Name: "ab", Code: ""}.Encode(),
			[]byte{CJoin, 0, 2, 'a', 'b', 0, 0, 0, 0}},
		{"join a mode", Join{Mode: ModeQuick, Game: "d"}.Encode(),
			[]byte{CJoin, 0, 0, 0, 0, 0, 1, 'd'}},
		{"welcome", Welcome{You: 1, Code: "B", MaxPlayers: 2, Game: "d", RoundsToWin: 3}.Encode(),
			[]byte{SWelcome, 1, 1, 'B', 2, 1, 'd', 3}},
		{"join on a touch screen", Join{Mode: ModeJoin, Name: "a", Code: "B", Touch: true}.Encode(),
			[]byte{CJoin, 2, 1, 'a', 1, 'B', 1, 0, 0}},
		{"practice join", Join{Mode: ModePractice, Seconds: 30}.Encode(),
			[]byte{CJoin, 3, 0, 0, 0, 30, 0}},
		{"practice", Practice{Seconds: 15, Text: "ab"}.Encode(),
			[]byte{SPractice, 15, 2, 0, 'a', 'b'}},
		{"practice end", PracticeEnd{WPM: 0x0102, Accuracy: 0x2710, Correct: 0x0304, Typed: 0x0506}.Encode(),
			[]byte{SPracticeEnd, 0x02, 0x01, 0x10, 0x27, 0x04, 0x03, 0x06, 0x05}},
		{"keys", Keys{{DtMs: 0x0102, Char: 'x'}}.Encode(),
			[]byte{CKeys, 1, 0x02, 0x01, 'x'}},
		{"progress", Progress{Round: 3, Elapsed: 0x0104 * time.Millisecond, Players: []PlayerProgress{{9, 0x0201, 0x0050}}}.Encode(),
			[]byte{SProgress, 3, 0x04, 0x01, 1, 9, 0x01, 0x02, 0x50, 0x00}},
		{"round end", RoundEnd{Round: 1, Players: []RoundResult{{2, 5, 6, true, 1}, {3, 7, 8, false, 2}}}.Encode(),
			[]byte{SRoundEnd, 1, 2, 2, 5, 0, 6, 0, 1, 3, 7, 0, 8, 0, 0, 1, 2}},
		{"lobby", Lobby{Host: 1, Players: []LobbyPlayer{{ID: 4, Name: "z", Alive: true, SignedIn: true, Provisional: true, Rating: 0x05dc}}}.Encode(),
			[]byte{SLobby, 1, 1, 4, 1, 'z', 0b111, 0xdc, 0x05}},
		{"lobby, touch screen", Lobby{Host: 1, Players: []LobbyPlayer{{ID: 4, Name: "z", Touch: true}}}.Encode(),
			[]byte{SLobby, 1, 1, 4, 1, 'z', 0b1000, 0, 0}},
		{"start", Start{}.Encode(), []byte{CStart}},
		{"game over", GameOver{ID: [16]byte{0xaa, 15: 0xbb}, Mode: "r", Order: []uint8{2, 0}}.Encode(),
			[]byte{SGameOver, 0xaa, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xbb, 1, 'r', 2, 2, 0}},
	}
	for _, c := range cases {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s = % x, want % x", c.name, c.got, c.want)
		}
	}
}

func TestDecodeRejectsTheWrongTypeAndOversizedBatches(t *testing.T) {
	if _, ok := DecodeWelcome(Pong(1).Encode()); ok {
		t.Error("decoded a Pong as a Welcome")
	}
	if _, ok := DecodeJoin(nil); ok {
		t.Error("decoded an empty frame")
	}
	big := []byte{CKeys, MaxKeysPerBatch + 1}
	big = append(big, make([]byte, 3*(MaxKeysPerBatch+1))...)
	if _, ok := DecodeKeys(big); ok {
		t.Error("accepted a batch over MaxKeysPerBatch")
	}
}

func TestEncodeClampsWhatTheWireCannotHold(t *testing.T) {
	long := strings.Repeat("n", 300)
	if m, _ := DecodeError(Error(long).Encode()); len(m) != 255 {
		t.Errorf("str8 kept %d bytes, want 255", len(m))
	}
	if m, _ := DecodeRoundStart(RoundStart{Countdown: -time.Second, Duration: 2 * time.Minute}.Encode()); m.Countdown != 0 || m.Duration != 65535*time.Millisecond {
		t.Errorf("durations = %v, %v; want 0 and 65.535s", m.Countdown, m.Duration)
	}
	if m, _ := DecodeKeys(make(Keys, MaxKeysPerBatch+10).Encode()); len(m) != MaxKeysPerBatch {
		t.Errorf("batch kept %d keys, want %d", len(m), MaxKeysPerBatch)
	}
}
