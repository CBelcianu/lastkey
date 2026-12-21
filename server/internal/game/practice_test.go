package game

import (
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/anticheat"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

const testRun = 150 * time.Millisecond

// startPractice starts a signed-in player's practice run, shortened to
// testRun, and returns it with its text.
func startPractice(t *testing.T, hub *Hub, userID int64) (*Client, *practice, string) {
	t.Helper()
	return startPracticeOf(t, hub, userID, testRun)
}

func startPracticeOf(t *testing.T, hub *Hub, userID int64, length time.Duration) (*Client, *practice, string) {
	t.Helper()
	c := NewClient()
	c.UserID = userID
	play, err := hub.Practice(c, 15)
	if err != nil {
		t.Fatal(err)
	}
	start, ok := protocol.DecodePractice(waitFor(t, c, protocol.SPractice))
	if !ok || start.Seconds != 15 || len(start.Text) < 1500 {
		t.Fatalf("practice start = %d s, %d characters, %v", start.Seconds, len(start.Text), ok)
	}
	p := play.(*practice)
	p.length = length
	return c, p, start.Text
}

func TestPracticeIsScoredFromItsFirstKey(t *testing.T) {
	hub := NewHub(fastConfig(16))
	// A second: speeds read 0 before then, as in a match.
	c, p, text := startPracticeOf(t, hub, 1, time.Second)

	time.Sleep(testRun) // the clock waits for the first key
	first := time.Now()
	keys := typeChars(text, 10)
	keys = append(keys, protocol.Key{DtMs: 100, Char: '#'}, protocol.Key{DtMs: 100, Char: protocol.Backspace})
	keys = append(keys, typeChars(text[10:], 5)...)
	p.Keys(c, keys)

	end, ok := protocol.DecodePracticeEnd(waitFor(t, c, protocol.SPracticeEnd))
	if took := time.Since(first); took < time.Second {
		t.Errorf("run ended %v after its first key, before its end", took)
	}
	// 15 correct characters in a second is 3 words in 1/60 of a minute.
	want := protocol.PracticeEnd{WPM: 180, Accuracy: 10000 * 15 / 16, Correct: 15, Typed: 16}
	if !ok || end != want {
		t.Errorf("practice end = %+v, want %+v", end, want)
	}

	p.Keys(c, typeChars(text, 5)) // after the end: ignored
	select {
	case msg := <-c.Out:
		t.Errorf("message %#x after the run ended", protocol.TypeOf(msg))
	case <-time.After(testRun):
	}
}

func TestPracticeGoesThroughTheAntiCheat(t *testing.T) {
	hub := NewHub(fastConfig(16))
	c, p, text := startPractice(t, hub, 1)

	p.Keys(c, typeChars(text, 45)) // 44 gaps of exactly 100 ms: a bot's cadence
	dq, ok := protocol.DecodeDisqualified(waitFor(t, c, protocol.SDisqualified))
	if !ok || anticheat.Reason(dq) != anticheat.ReasonCadence {
		t.Errorf("disqualified for %v, want cadence", dq)
	}
	select {
	case msg := <-c.Out:
		t.Errorf("message %#x after the disqualification", protocol.TypeOf(msg))
	case <-time.After(testRun + practiceGrace):
	}
}

func TestPracticeLeftBeforeItsEndIsDropped(t *testing.T) {
	hub := NewHub(fastConfig(16))
	c, p, text := startPractice(t, hub, 1)

	p.Keys(c, typeChars(text, 5))
	hub.Leave(c, p)
	select {
	case msg := <-c.Out:
		t.Errorf("message %#x from a run that was left", protocol.TypeOf(msg))
	case <-time.After(testRun + practiceGrace + 50*time.Millisecond):
	}
}

func TestPracticeIsForSignedInPlayersAndItsLengths(t *testing.T) {
	hub := NewHub(fastConfig(16))
	if _, err := hub.Practice(NewClient(), 15); err != ErrPracticeSignedIn {
		t.Errorf("guest practice: err = %v, want %v", err, ErrPracticeSignedIn)
	}
	c := NewClient()
	c.UserID = 1
	if _, err := hub.Practice(c, 20); err != ErrPracticeLength {
		t.Errorf("20 s practice: err = %v, want %v", err, ErrPracticeLength)
	}
	for _, s := range PracticeLengths {
		if _, err := hub.Practice(c, s); err != nil {
			t.Errorf("%d s practice: %v", s, err)
		}
	}
}

// An account practices or plays one game at a time, like two games: joining
// a match elsewhere drops the run and closes its connection.
func TestJoiningAMatchElsewhereEndsAPractice(t *testing.T) {
	hub := NewHub(fastConfig(16))
	c, p, text := startPractice(t, hub, 7)
	p.Keys(c, typeChars(text, 5))

	other := NewClient()
	other.UserID = 7
	if _, err := hub.Join(other, protocol.ModeQuick, Entrant{Name: "ada"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := c.KickReason(); got != ErrPlayingElsewhere.Error() {
		t.Errorf("practice connection kick reason = %q", got)
	}
	time.Sleep(testRun + practiceGrace + 50*time.Millisecond)
	for len(c.Out) > 0 {
		if msg := <-c.Out; protocol.TypeOf(msg) == protocol.SPracticeEnd {
			t.Error("a dropped run was scored")
		}
	}
}
