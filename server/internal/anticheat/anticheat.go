// Package anticheat judges whether a player's keystrokes look human.
//
// Clients report the gap before each keystroke (dtMs). Those numbers come
// from the player's machine and can be forged, so they are only trusted as
// far as the server can check them against what it observes:
//
//   - Clock: a client cannot claim more time passed than really did. The
//     claimed timeline is compared with batch arrival times on the server.
//     A bot that sends keys faster than it claims to type them drifts ahead
//     of real time and is disqualified.
//   - Cadence: human inter-key gaps vary a lot (coefficient of variation
//     around 0.3 to 0.6). Scripts and macros are far more regular.
//   - Speed and rate: sustained speed above the human range, or many keys
//     over the server's rate limit, are flagged for review.
//
// What this does not catch: a bot that sends keys at a human pace with
// human-like jitter is indistinguishable by timing alone. Catching those needs
// signals across games (sudden jumps against rating history) and review.
//
// A Tracker is used from one goroutine (the room's) and does not allocate
// per keystroke.
package anticheat

import (
	"fmt"
	"math"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

// Reason says why a player was flagged. Values are sent to clients in the
// Disqualified message, so keep them stable.
type Reason uint8

const (
	ReasonNone    Reason = 0
	ReasonClock   Reason = 1 // claimed key times ran ahead of real time
	ReasonCadence Reason = 2 // inter-key timing is machine-regular
	ReasonSpeed   Reason = 3 // sustained speed above the human range
	ReasonRate    Reason = 4 // many keys over the rate limit
)

func (r Reason) String() string {
	switch r {
	case ReasonClock:
		return "clock"
	case ReasonCadence:
		return "cadence"
	case ReasonSpeed:
		return "speed"
	case ReasonRate:
		return "rate"
	}
	return "none"
}

// NumReasons is one more than the largest Reason, for per-reason counters.
const NumReasons = 5

type Severity uint8

const (
	Review     Severity = iota // recorded for later review; no effect on the game
	Disqualify                 // the player is eliminated
)

func (s Severity) String() string {
	if s == Disqualify {
		return "disqualify"
	}
	return "review"
}

type Flag struct {
	Reason   Reason
	Severity Severity
	Detail   string
}

func (f Flag) String() string { return fmt.Sprintf("%s/%s: %s", f.Severity, f.Reason, f.Detail) }

type Config struct {
	// Clock check. The baseline is the smallest (arrival - claimed) offset
	// seen during the first ClockCalibration of claimed typing time. Later,
	// claims may run ahead of that baseline by at most
	// ClockTolerance + ClockToleranceFrac * claimed time.
	//
	// The tolerance is generous on purpose: speed is scored from server time,
	// so a few percent of claimed time buys a cheater nothing, while network
	// stalls at the start of a round shift honest offsets by a constant.
	ClockCalibration   time.Duration
	ClockTolerance     time.Duration
	ClockToleranceFrac float64

	// Cadence check over inter-key gaps; gaps longer than CadenceMaxGap are
	// pauses and are ignored.
	CadenceMinSamples   int
	CadenceMaxGap       time.Duration
	CadenceDisqualifyCV float64
	CadenceReviewCV     float64

	// Speed check (review only).
	MaxHumanWPM      float64
	MinCharsForSpeed int

	// Rate check (review only): keys dropped by the server's rate limiter.
	RateDropReview int
}

func DefaultConfig() Config {
	return Config{
		ClockCalibration:    2 * time.Second,
		ClockTolerance:      1500 * time.Millisecond,
		ClockToleranceFrac:  0.05,
		CadenceMinSamples:   40,
		CadenceMaxGap:       time.Second,
		CadenceDisqualifyCV: 0.10,
		CadenceReviewCV:     0.20,
		MaxHumanWPM:         250,
		MinCharsForSpeed:    50,
		RateDropReview:      20,
	}
}

// Tracker accumulates one player's keystrokes for one round.
type Tracker struct {
	cfg *Config

	started      bool
	firstArrival time.Time
	claimedMs    int64 // claimed time from the round's first key to the latest one
	calibrated   bool  // calibration window has passed
	haveBaseline bool
	baseline     time.Duration
	maxAhead     time.Duration
	clockFlagged bool

	// Welford running mean and variance of inter-key gaps, in ms.
	n        int
	mean, m2 float64

	dropped int
}

func NewTracker(cfg *Config) Tracker { return Tracker{cfg: cfg} }

// Reset starts a new round.
func (t *Tracker) Reset() { *t = Tracker{cfg: t.cfg} }

// Observe records one batch of keys that arrived at the server at arrival.
// It returns a disqualifying flag the first time the clock check fails.
func (t *Tracker) Observe(keys []protocol.Key, arrival time.Time) *Flag {
	if len(keys) == 0 {
		return nil
	}
	maxGap := t.cfg.CadenceMaxGap.Milliseconds()
	for _, k := range keys {
		if !t.started {
			// The round's first key: its gap reaches back before the round.
			t.started = true
			t.firstArrival = arrival
			continue
		}
		dt := int64(k.DtMs)
		t.claimedMs += dt
		if dt <= maxGap {
			t.n++
			d := float64(dt) - t.mean
			t.mean += d / float64(t.n)
			t.m2 += d * (float64(dt) - t.mean)
		}
	}

	// The last key in the batch was typed most recently, so it gives the
	// tightest bound: it cannot have been typed after it arrived.
	claimed := time.Duration(t.claimedMs) * time.Millisecond
	offset := arrival.Sub(t.firstArrival) - claimed

	if !t.calibrated {
		if !t.haveBaseline || offset < t.baseline {
			t.baseline, t.haveBaseline = offset, true
		}
		if claimed >= t.cfg.ClockCalibration {
			t.calibrated = true
		}
		return nil
	}

	ahead := t.baseline - offset
	if ahead > t.maxAhead {
		t.maxAhead = ahead
	}
	limit := t.cfg.ClockTolerance + time.Duration(t.cfg.ClockToleranceFrac*float64(claimed))
	if ahead > limit && !t.clockFlagged {
		t.clockFlagged = true
		return &Flag{ReasonClock, Disqualify, fmt.Sprintf(
			"claimed key times ran %v ahead of real time after %v of typing (limit %v)",
			ahead.Round(time.Millisecond), claimed.Round(time.Millisecond), limit.Round(time.Millisecond))}
	}
	return nil
}

// Dropped records keys the server's rate limiter rejected.
func (t *Tracker) Dropped(n int) { t.dropped += n }

// CV is the coefficient of variation of inter-key gaps so far, and the
// number of gaps it is based on. Gaps that average under 5 ms count as
// perfectly regular: no human sustains that.
func (t *Tracker) CV() (float64, int) {
	if t.n < 2 || t.mean < 5 {
		return 0, t.n
	}
	return math.Sqrt(t.m2/float64(t.n-1)) / t.mean, t.n
}

// Evaluate returns the end-of-round flags, given the server-measured net WPM
// and correctly typed characters. A clock flag already returned by Observe is
// not repeated.
func (t *Tracker) Evaluate(wpm float64, correct int) []Flag {
	var flags []Flag
	if cv, n := t.CV(); n >= t.cfg.CadenceMinSamples {
		detail := fmt.Sprintf("inter-key timing CV %.3f over %d gaps (mean %.0f ms)", cv, n, t.mean)
		switch {
		case cv < t.cfg.CadenceDisqualifyCV:
			flags = append(flags, Flag{ReasonCadence, Disqualify, detail})
		case cv < t.cfg.CadenceReviewCV:
			flags = append(flags, Flag{ReasonCadence, Review, detail})
		}
	}
	if correct >= t.cfg.MinCharsForSpeed && wpm > t.cfg.MaxHumanWPM {
		flags = append(flags, Flag{ReasonSpeed, Review, fmt.Sprintf("%.0f WPM over %d characters", wpm, correct)})
	}
	if t.dropped >= t.cfg.RateDropReview {
		flags = append(flags, Flag{ReasonRate, Review, fmt.Sprintf("%d keys over the rate limit", t.dropped)})
	}
	return flags
}
