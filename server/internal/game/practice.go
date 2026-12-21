package game

import (
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/anticheat"
	"github.com/CBelcianu/lastkey/server/internal/protocol"
)

// PracticeLengths are the lengths of practice run a player can pick, in
// seconds. Adding one here is all it takes to offer it.
var PracticeLengths = []int{15, 30, 60}

const (
	// practiceWords is enough text for 60 seconds at any human speed, so a
	// run never needs more mid-way. About 2,000 characters.
	practiceWords = 360

	// practiceGrace is how long after a run's end its last keys may still
	// arrive. The client stops typing at its own end, which it reckons from
	// its first key; the server reckons from that key's arrival, so the two
	// ends differ by network jitter and the client's key batching.
	practiceGrace = 250 * time.Millisecond
)

var (
	ErrPracticeLength   = errors.New("no practice of that length")
	ErrPracticeSignedIn = errors.New("sign in to practice on the server")
)

// Play is what a connection is doing once it has joined: playing in a match
// room or a practice run. The connection passes on what its player sends.
type Play interface {
	Keys(c *Client, keys protocol.Keys)
	Start(c *Client)
	Ping(c *Client, nonce uint32)
	Leave(c *Client)
}

// PracticeResult is a finished practice run, reported for profile stats.
// Runs left before their end, or disqualified, aren't reported.
type PracticeResult struct {
	RunID   GameID // a UUIDv7, like a game's
	UserID  int64
	Seconds int  // the run's length, one of PracticeLengths
	Touch   bool // typed on a touch screen's keyboard
	EndedAt time.Time
	Speed   Speed
}

// practice is one solo run, scored like a match round: the clock starts
// when the first key arrives, and the run ends after its length in server
// time. The keys go through the match anti-cheat. A run the player leaves
// before its end is dropped.
//
// It needs no goroutine of its own: its connection's reader calls it, and a
// timer ends the run. A lock covers the two, and a leave from another
// connection taking over the account.
type practice struct {
	c       *Client
	seconds int
	length  time.Duration
	touch   bool
	text    []byte
	onEnd   func(PracticeResult) // may be nil
	onStop  func()               // called when the run ends in any way; may be nil

	mu      sync.Mutex
	over    bool
	moving  bool      // move the player once the run is over
	started time.Time // the first key's arrival; zero before it
	timer   *time.Timer
	attempt attempt
	limit   keyLimiter
	ac      anticheat.Tracker
}

// newPractice starts a run of length seconds for c and sends it its text.
// onEnd, if not nil, hears of the run if it finishes; it must not block.
func newPractice(cfg *Config, c *Client, seconds int, touch bool, onEnd func(PracticeResult)) (*practice, error) {
	if !slices.Contains(PracticeLengths, seconds) {
		return nil, ErrPracticeLength
	}
	if c.UserID == 0 {
		return nil, ErrPracticeSignedIn // guests practice in the browser
	}
	p := &practice{
		c:       c,
		seconds: seconds,
		length:  time.Duration(seconds) * time.Second,
		touch:   touch,
		onEnd:   onEnd,
		text:    RandomText(practiceWords, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))),
		ac:      anticheat.NewTracker(&cfg.AntiCheat),
		limit:   newKeyLimiter(cfg.KeyRate, cfg.KeyBurst, time.Now()),
	}
	p.attempt.reset(len(p.text))
	c.Send(protocol.Practice{Seconds: uint8(seconds), Text: string(p.text)}.Encode())
	return p, nil
}

func (p *practice) Keys(c *Client, keys protocol.Keys) {
	arrival := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return
	}
	if p.started.IsZero() {
		p.started = arrival
		p.timer = time.AfterFunc(p.length+practiceGrace, p.end)
	} else if arrival.Sub(p.started) > p.length+practiceGrace {
		p.finish() // the timer is about to: these keys are too late
		return
	}
	stats.KeysIn.Add(uint64(len(keys)))

	if f := p.ac.Observe(keys, arrival); f != nil {
		p.disqualify(*f)
		return
	}
	allowed := p.limit.allow(len(keys), arrival)
	if dropped := len(keys) - allowed; dropped > 0 {
		stats.KeysDropped.Add(uint64(dropped))
		p.ac.Dropped(dropped)
	}
	if p.attempt.typeKeys(p.text, keys[:allowed], arrival.Sub(p.started)) {
		p.finish() // typed all the text: a run can't get faster than that
	}
}

// Start does nothing: a run starts with its first key.
func (p *practice) Start(*Client) {}

func (p *practice) Ping(c *Client, nonce uint32) { c.Send(protocol.Pong(nonce).Encode()) }

// Leave drops the run, unfinished.
func (p *practice) Leave(*Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop()
}

// drain moves the player to the node replacing this one: now if they
// haven't started typing, or else once the run is over.
func (p *practice) drain() {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.over:
	case p.started.IsZero():
		p.stop()
		p.c.Move()
	default:
		p.moving = true
	}
}

// end is the run's timer.
func (p *practice) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.over {
		p.finish()
	}
}

// finish scores the run and sends the player its score, or the reason the
// anti-cheat disqualified it.
func (p *practice) finish() {
	p.stop()
	defer p.moveOn()
	speed := Speed{
		WPM:      p.attempt.wpm(p.length, p.length),
		Accuracy: p.attempt.accuracy(),
		Correct:  p.attempt.correct,
	}
	for _, f := range p.ac.Evaluate(float64(speed.WPM), p.attempt.correct) {
		if f.Severity == anticheat.Disqualify {
			p.disqualify(f)
			return
		}
		speed.Flagged = true
		stats.Reviews[f.Reason].Add(1)
	}
	p.c.Send(protocol.PracticeEnd{
		WPM:      speed.WPM,
		Accuracy: speed.Accuracy,
		Correct:  uint16(speed.Correct),
		Typed:    uint16(min(p.attempt.typed, 0xffff)),
	}.Encode())
	if p.onEnd != nil {
		now := time.Now()
		p.onEnd(PracticeResult{
			RunID: NewGameID(now), UserID: p.c.UserID, Seconds: p.seconds,
			Touch: p.touch, EndedAt: now, Speed: speed,
		})
	}
}

func (p *practice) disqualify(f anticheat.Flag) {
	p.stop()
	defer p.moveOn()
	stats.Disqualified[f.Reason].Add(1)
	p.c.Send(protocol.Disqualified(f.Reason).Encode())
}

func (p *practice) moveOn() {
	if p.moving {
		p.c.Move()
	}
}

func (p *practice) stop() {
	p.over = true
	if p.onStop != nil {
		p.onStop()
	}
	if p.timer != nil {
		p.timer.Stop()
	}
}
