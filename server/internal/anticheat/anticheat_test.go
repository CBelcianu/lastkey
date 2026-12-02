package anticheat

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

const batchMs = 50 // the web client flushes keys every 50 ms

// stream is one round of typing: when each key was really typed (ms from the
// start) and the gap the client claims for it.
type stream struct {
	typed   []float64
	claimed []uint16
}

// human types n keys with log-normal gaps (CV about 0.45, mean about mean ms)
// and reports them honestly, the way the web client does: gaps between
// rounded absolute timestamps.
func human(rng *rand.Rand, n int, mean float64) stream {
	const sigma = 0.43
	mu := math.Log(mean) - sigma*sigma/2
	s := stream{}
	t, prev := 0.0, 0.0
	for i := 0; i < n; i++ {
		if i > 0 {
			t += math.Exp(mu + sigma*rng.NormFloat64())
		}
		s.typed = append(s.typed, t)
		dt := 0.0
		if i > 0 {
			dt = math.Round(t) - math.Round(prev)
		}
		s.claimed = append(s.claimed, uint16(dt))
		prev = t
	}
	return s
}

// metronome types n keys exactly gap ms apart, as a macro would.
func metronome(n int, gap float64) stream {
	s := stream{}
	for i := 0; i < n; i++ {
		s.typed = append(s.typed, float64(i)*gap)
		dt := uint16(gap)
		if i == 0 {
			dt = 0
		}
		s.claimed = append(s.claimed, dt)
	}
	return s
}

// feed sends the stream in 50 ms batches; delay gives each batch's network
// delay from its send time. It returns the first disqualifying clock flag.
func feed(tr *Tracker, s stream, delay func(sendMs float64) float64) *Flag {
	start := time.Unix(1_000_000, 0)
	var got *Flag
	i := 0
	for send := float64(batchMs); i < len(s.typed); send += batchMs {
		j := i
		for j < len(s.typed) && s.typed[j] <= send {
			j++
		}
		if j == i {
			continue
		}
		keys := make([]protocol.Key, 0, j-i)
		for k := i; k < j; k++ {
			keys = append(keys, protocol.Key{DtMs: s.claimed[k], Char: 'a'})
		}
		arrival := start.Add(time.Duration((send + delay(send)) * float64(time.Millisecond)))
		if f := tr.Observe(keys, arrival); f != nil && got == nil {
			got = f
		}
		i = j
	}
	return got
}

func jitter(rng *rand.Rand) func(float64) float64 {
	return func(float64) float64 { return 20 + 60*rng.Float64() }
}

func newTracker() *Tracker {
	cfg := DefaultConfig()
	tr := NewTracker(&cfg)
	return &tr
}

func TestHonestTypistsAreNeverFlagged(t *testing.T) {
	for seed := uint64(0); seed < 500; seed++ {
		rng := rand.New(rand.NewPCG(seed, 1))
		mean := 60 + 200*rng.Float64() // about 45 to 200 WPM
		tr := newTracker()
		if f := feed(tr, human(rng, 400, mean), jitter(rng)); f != nil {
			t.Fatalf("seed %d: honest typist flagged: %v", seed, f)
		}
		if flags := tr.Evaluate(120, 300); len(flags) > 0 {
			t.Fatalf("seed %d: honest typist flagged at round end: %v", seed, flags)
		}
	}
}

func TestNetworkStallsDoNotLookLikeCheating(t *testing.T) {
	cases := map[string]func(float64) float64{
		// Everything sent in the first second arrives at once at 1 s.
		"stall at start": func(send float64) float64 {
			if send < 1000 {
				return 1000 - send + 30
			}
			return 30
		},
		// A 3 s freeze mid-round.
		"stall mid-round": func(send float64) float64 {
			if send > 5000 && send < 8000 {
				return 8000 - send + 30
			}
			return 30
		},
		// Latency jumps from 400 ms down to 20 ms after calibration.
		"route gets faster": func(send float64) float64 {
			if send < 3000 {
				return 400
			}
			return 20
		},
	}
	for name, delay := range cases {
		rng := rand.New(rand.NewPCG(7, 7))
		tr := newTracker()
		if f := feed(tr, human(rng, 300, 110), delay); f != nil {
			t.Errorf("%s: flagged: %v", name, f)
		}
	}
}

func TestClaimingSlowerTypingThanRealIsDisqualified(t *testing.T) {
	// The bot sends keys every 50 ms (240 WPM) but claims human gaps of
	// about 120 ms so its rhythm looks natural.
	rng := rand.New(rand.NewPCG(3, 3))
	s := human(rng, 300, 120)
	for i := range s.typed {
		s.typed[i] = float64(i) * 50
	}
	f := feed(newTracker(), s, jitter(rng))
	if f == nil || f.Reason != ReasonClock || f.Severity != Disqualify {
		t.Fatalf("got %v, want a clock disqualification", f)
	}
}

func TestMachineRegularTypingIsDisqualified(t *testing.T) {
	tr := newTracker()
	if f := feed(tr, metronome(200, 100), jitter(rand.New(rand.NewPCG(1, 1)))); f != nil {
		t.Fatalf("metronome failed the clock check, but its clock is honest: %v", f)
	}
	flags := tr.Evaluate(120, 200)
	if len(flags) != 1 || flags[0].Reason != ReasonCadence || flags[0].Severity != Disqualify {
		t.Fatalf("flags = %v, want one cadence disqualification", flags)
	}
}

func TestZeroGapsAreDisqualified(t *testing.T) {
	// A script that injects keys without timing reports every gap as 0.
	tr := newTracker()
	keys := make([]protocol.Key, 60)
	tr.Observe(keys, time.Now())
	flags := tr.Evaluate(100, 60)
	if len(flags) != 1 || flags[0].Reason != ReasonCadence || flags[0].Severity != Disqualify {
		t.Fatalf("flags = %v, want one cadence disqualification", flags)
	}
}

func TestSlightlyTooRegularTypingIsOnlyReviewed(t *testing.T) {
	// Gaps alternating 85 and 115 ms: CV 0.15, unusually even for a person.
	s := metronome(200, 100)
	for i := 1; i < len(s.claimed); i++ {
		s.claimed[i] = uint16(100 + 15*(1-2*(i%2)))
	}
	tr := newTracker()
	feed(tr, s, func(float64) float64 { return 30 })
	flags := tr.Evaluate(120, 200)
	if len(flags) != 1 || flags[0].Reason != ReasonCadence || flags[0].Severity != Review {
		t.Fatalf("flags = %v, want one cadence review", flags)
	}
}

func TestSpeedAndRateAreReviewed(t *testing.T) {
	tr := newTracker()
	tr.Dropped(25)
	flags := tr.Evaluate(280, 400)
	if len(flags) != 2 || flags[0].Reason != ReasonSpeed || flags[1].Reason != ReasonRate {
		t.Fatalf("flags = %v, want speed and rate reviews", flags)
	}
	for _, f := range flags {
		if f.Severity != Review {
			t.Fatalf("%v should only be a review", f)
		}
	}
}

func TestShortBurstsAreNotJudged(t *testing.T) {
	tr := newTracker()
	feed(tr, metronome(20, 100), func(float64) float64 { return 30 })
	if flags := tr.Evaluate(300, 20); len(flags) > 0 {
		t.Fatalf("20 keys is too little evidence, got %v", flags)
	}
}

func BenchmarkObserve(b *testing.B) {
	tr := newTracker()
	keys := make([]protocol.Key, 6)
	for i := range keys {
		keys[i] = protocol.Key{DtMs: uint16(80 + 20*i), Char: 'a'}
	}
	now := time.Now()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		now = now.Add(50 * time.Millisecond)
		tr.Observe(keys, now)
	}
}
