package game

import (
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

// attempt is one player's typing in one round: what they typed, how much of
// the text they have right, and when they finished.
//
// Only the correctly typed prefix scores: after a typo, nothing counts until
// it is backspaced, even characters that happen to match.
type attempt struct {
	input      []byte
	correct    int // length of the correctly typed prefix
	errors     int // wrong characters typed, including ones later fixed
	typed      int // characters typed, not counting backspaces
	finished   bool
	finishedAt time.Duration // since typing opened
}

// reset starts a new round on a text of textLen bytes.
func (a *attempt) reset(textLen int) {
	if cap(a.input) < textLen {
		a.input = make([]byte, 0, textLen)
	}
	*a = attempt{input: a.input[:0]}
}

// typeKeys applies a batch of keystrokes against text, at the given time
// since typing opened. Typing past the end of the text is ignored. It
// reports whether the batch completed the text.
func (a *attempt) typeKeys(text []byte, keys []protocol.Key, at time.Duration) (finished bool) {
	if a.finished {
		return false
	}
	for _, k := range keys {
		if k.Char == protocol.Backspace {
			if n := len(a.input); n > 0 {
				a.input = a.input[:n-1]
				a.correct = min(a.correct, n-1)
			}
			continue
		}
		i := len(a.input)
		if i >= len(text) {
			continue
		}
		a.input = append(a.input, k.Char)
		a.typed++
		if k.Char != text[i] {
			a.errors++
		} else if a.correct == i {
			a.correct++
		}
	}
	if a.correct == len(text) {
		a.finished, a.finishedAt = true, at
	}
	return a.finished
}

// wpm is the speed of the correct prefix, in standard five-character words
// per minute, sinceStart into a round of length round. It reads 0 for the
// first second, when it would swing wildly.
func (a *attempt) wpm(sinceStart, round time.Duration) uint16 {
	elapsed := sinceStart
	if a.finished {
		elapsed = a.finishedAt
	}
	elapsed = min(elapsed, round)
	if elapsed < time.Second {
		return 0
	}
	return uint16(float64(a.correct) / 5 / elapsed.Minutes())
}

// accuracy is the share of typed characters that were right where they
// were typed, in hundredths of a percent; backspaces don't count. With
// nothing typed it is 0.
func (a *attempt) accuracy() uint16 {
	if a.typed == 0 {
		return 0
	}
	return uint16((a.typed - a.errors) * 10000 / a.typed)
}

// beats reports whether a ranks above b: more correct characters, then the
// earlier finish, then fewer errors.
func (a *attempt) beats(b *attempt) bool {
	if a.correct != b.correct {
		return a.correct > b.correct
	}
	if a.finished && b.finished && a.finishedAt != b.finishedAt {
		return a.finishedAt < b.finishedAt
	}
	return a.errors < b.errors
}

// keyLimiter is a token bucket that caps how fast a player may type:
// rate keys per second sustained, with bursts of up to burst keys.
type keyLimiter struct {
	rate, burst float64
	tokens      float64
	at          time.Time
}

func newKeyLimiter(rate, burst float64, now time.Time) keyLimiter {
	return keyLimiter{rate: rate, burst: burst, tokens: burst, at: now}
}

// allow takes up to n keys at time now and returns how many are allowed.
// The rest are dropped.
func (l *keyLimiter) allow(n int, now time.Time) int {
	l.tokens = min(l.tokens+now.Sub(l.at).Seconds()*l.rate, l.burst)
	l.at = now
	ok := min(n, int(l.tokens))
	l.tokens -= float64(ok)
	return ok
}
