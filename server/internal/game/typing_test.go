package game

import (
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

func key(ch byte) protocol.Key { return protocol.Key{DtMs: 100, Char: ch} }

func keysOf(s string) []protocol.Key {
	keys := make([]protocol.Key, len(s))
	for i := range s {
		keys[i] = key(s[i])
	}
	return keys
}

func TestAttemptCountsOnlyTheCorrectPrefix(t *testing.T) {
	text := []byte("hello world")
	var a attempt
	a.reset(len(text))
	// "hexlo": the x is wrong, so only "he" counts even though "lo" match.
	a.typeKeys(text, keysOf("hexlo"), time.Second)
	if a.correct != 2 || a.errors != 1 {
		t.Fatalf("correct=%d errors=%d, want 2 and 1", a.correct, a.errors)
	}
	// Backspace back to "he", then fix it.
	a.typeKeys(text, keysOf("\b\b\bllo"), time.Second)
	if a.correct != 5 || string(a.input) != "hello" {
		t.Fatalf("correct=%d input=%q, want 5 and hello", a.correct, a.input)
	}
}

// Accuracy counts each typed character once, right or wrong where it was
// typed, and ignores backspaces; fixing a typo doesn't undo it.
func TestAttemptAccuracy(t *testing.T) {
	text := []byte("hello world")
	var a attempt
	a.reset(len(text))
	if got := a.accuracy(); got != 0 {
		t.Errorf("accuracy with nothing typed = %d, want 0", got)
	}
	a.typeKeys(text, keysOf("hexlo\b\b\bllo"), time.Second) // 8 typed, 1 wrong
	if got := a.accuracy(); got != 8750 {
		t.Errorf("accuracy = %d, want 8750", got)
	}
}

func TestAttemptFinishesOnTheLastCorrectCharacter(t *testing.T) {
	text := []byte("ab")
	var a attempt
	a.reset(len(text))
	if a.typeKeys(text, keysOf("a"), time.Second) {
		t.Fatal("finished after one of two characters")
	}
	if !a.typeKeys(text, keysOf("bzz"), 3*time.Second) || a.finishedAt != 3*time.Second {
		t.Fatalf("finished=%v at %v, want true at 3s", a.finished, a.finishedAt)
	}
	if a.typeKeys(text, keysOf("\b"), 4*time.Second) || a.correct != 2 {
		t.Fatal("keys after finishing changed the attempt")
	}
	a.reset(len(text))
	if a.finished || a.correct != 0 || len(a.input) != 0 {
		t.Fatalf("reset left %+v", a)
	}
}

func TestAttemptWPM(t *testing.T) {
	a := attempt{correct: 100} // 20 words
	if got := a.wpm(30*time.Second, time.Minute); got != 40 {
		t.Errorf("20 words in 30s = %d wpm, want 40", got)
	}
	if got := a.wpm(500*time.Millisecond, time.Minute); got != 0 {
		t.Errorf("wpm in the first second = %d, want 0", got)
	}
	if got := a.wpm(2*time.Minute, time.Minute); got != 20 {
		t.Errorf("wpm after the round = %d, want 20 (clamped to the round)", got)
	}
	a.finished, a.finishedAt = true, 15*time.Second
	if got := a.wpm(time.Minute, time.Minute); got != 80 {
		t.Errorf("finished in 15s = %d wpm, want 80", got)
	}
}

func TestAttemptRanking(t *testing.T) {
	cases := []struct {
		name string
		a, b attempt
	}{
		{"more correct", attempt{correct: 10, errors: 9}, attempt{correct: 9}},
		{"earlier finish", attempt{correct: 5, finished: true, finishedAt: time.Second, errors: 3},
			attempt{correct: 5, finished: true, finishedAt: 2 * time.Second}},
		{"fewer errors", attempt{correct: 5, errors: 1}, attempt{correct: 5, errors: 2}},
	}
	for _, c := range cases {
		if !c.a.beats(&c.b) || c.b.beats(&c.a) {
			t.Errorf("%s: a should rank above b", c.name)
		}
	}
}

func TestKeyLimiterAllowsBurstThenRate(t *testing.T) {
	now := time.Unix(0, 0)
	l := newKeyLimiter(25, 40, now)
	if got := l.allow(64, now); got != 40 {
		t.Fatalf("first batch allowed %d, want the burst of 40", got)
	}
	if got := l.allow(64, now.Add(time.Second)); got != 25 {
		t.Fatalf("a second later allowed %d, want the rate of 25", got)
	}
	if got := l.allow(10, now.Add(time.Hour)); got != 10 {
		t.Fatalf("after a long pause allowed %d of 10", got)
	}
	if l.tokens != 30 {
		t.Fatalf("tokens = %v, want the burst of 40 minus 10", l.tokens)
	}
}
