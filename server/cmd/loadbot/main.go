// Command loadbot simulates many typists playing quick-play games against a
// game node, and reports throughput and round-trip latency through the room
// loop (ping -> room goroutine -> pong).
//
// Honest bots type with human-like, irregular gaps between keys. With
// -cheaters, a fraction of bots cheat instead, so a run reports both how many
// cheaters the anti-cheat caught and how many honest bots it wrongly
// disqualified.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/protocol"
	"github.com/coder/websocket"
)

var (
	url        = flag.String("url", "ws://localhost:8080/ws", "game node WebSocket URL")
	bots       = flag.Int("n", 200, "number of simulated players")
	ramp       = flag.Duration("ramp", 5*time.Second, "time over which to connect all bots")
	duration   = flag.Duration("d", 60*time.Second, "test duration")
	wpmMin     = flag.Float64("wpm-min", 40, "slowest bot WPM")
	wpmMax     = flag.Float64("wpm-max", 140, "fastest bot WPM")
	errRate    = flag.Float64("err", 0.03, "chance per character of a typo that is then corrected")
	batchEvery = flag.Duration("batch", 100*time.Millisecond, "how often a bot sends a key batch")
	report     = flag.Duration("report", 5*time.Second, "report interval")
	cheaters   = flag.Float64("cheaters", 0, "fraction of bots that cheat")
	cheatMode  = flag.String("cheat", "clock", "how cheaters cheat: metronome (identical key gaps) or clock (type twice as fast as they claim)")
)

type kind uint8

const (
	honest    kind = iota
	metronome      // identical gaps between keys, like a macro
	clockLiar      // types twice as fast as the gaps it reports
)

// humanSigma gives log-normal key gaps a coefficient of variation of about 0.45.
const humanSigma = 0.43

var (
	connected   atomic.Int64
	connectErrs atomic.Int64
	gamesDone   atomic.Int64
	msgsIn      atomic.Int64
	bytesIn     atomic.Int64
	keysOut     atomic.Int64
	serverErrs  atomic.Int64
	cheaterBots atomic.Int64
	dqHonest    atomic.Int64 // false positives
	dqCheater   atomic.Int64

	rttMu sync.Mutex
	rtts  []time.Duration
)

func main() {
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()

	var wg sync.WaitGroup
	go func() {
		step := *ramp / time.Duration(max(*bots, 1))
		for i := 0; i < *bots && ctx.Err() == nil; i++ {
			wg.Add(1)
			wpm := *wpmMin + rand.Float64()*(*wpmMax-*wpmMin)
			k := honest
			if rand.Float64() < *cheaters {
				k = clockLiar
				if *cheatMode == "metronome" {
					k = metronome
				}
				cheaterBots.Add(1)
			}
			go func(i int) { defer wg.Done(); runBot(ctx, i, wpm, k) }(i)
			time.Sleep(step)
		}
	}()

	start := time.Now()
	t := time.NewTicker(*report)
	defer t.Stop()
	var lastMsgs, lastBytes, lastKeys int64
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			printReport(time.Since(start), 0, 0, 0)
			return
		case <-t.C:
			m, b, k := msgsIn.Load(), bytesIn.Load(), keysOut.Load()
			secs := report.Seconds()
			printReport(time.Since(start), float64(m-lastMsgs)/secs, float64(b-lastBytes)/secs, float64(k-lastKeys)/secs)
			lastMsgs, lastBytes, lastKeys = m, b, k
		}
	}
}

func printReport(elapsed time.Duration, msgsPerSec, bytesPerSec, keysPerSec float64) {
	rttMu.Lock()
	sample := rtts
	rtts = nil
	rttMu.Unlock()
	slices.Sort(sample)
	pct := func(p float64) time.Duration {
		if len(sample) == 0 {
			return 0
		}
		return sample[int(p*float64(len(sample)-1))]
	}
	fmt.Printf("[%5.0fs] conns=%d connErr=%d games=%d srvErr=%d | in %.0f msg/s %.1f KB/s | keys out %.0f/s | rtt p50=%v p99=%v max=%v (n=%d) | dq: cheaters %d (of %d bots), honest %d\n",
		elapsed.Seconds(), connected.Load(), connectErrs.Load(), gamesDone.Load(), serverErrs.Load(),
		msgsPerSec, bytesPerSec/1024, keysPerSec,
		pct(0.5).Round(time.Microsecond), pct(0.99).Round(time.Microsecond), pct(1).Round(time.Microsecond), len(sample),
		dqCheater.Load(), cheaterBots.Load(), dqHonest.Load())
}

// bot is one simulated player.
type bot struct {
	conn    *websocket.Conn
	kind    kind
	meanGap float64 // ms between keys

	mu     sync.Mutex
	id     uint8
	text   string
	pos    int // next character of text to type
	typing bool
	nextAt time.Time // when the next key is due
	lastMs int64     // rounded time of the previous key, 0 before the first
	queue  []queued  // keys decided but not yet sent (a typo and its fix)
}

type queued struct {
	char    byte
	advance bool // typing it moves on to the next character of the text
}

func runBot(ctx context.Context, i int, wpm float64, k kind) {
	conn, _, err := websocket.Dial(ctx, *url, nil)
	if err != nil {
		connectErrs.Add(1)
		if connectErrs.Load() <= 5 {
			log.Printf("bot %d: dial: %v", i, err)
		}
		return
	}
	defer conn.CloseNow()
	connected.Add(1)
	defer connected.Add(-1)

	b := &bot{conn: conn, kind: k, meanGap: 60000 / (wpm * 5)}
	if err := b.join(ctx, fmt.Sprintf("bot%d", i)); err != nil {
		return
	}
	go b.typeLoop(ctx)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		msgsIn.Add(1)
		bytesIn.Add(int64(len(data)))
		b.handle(ctx, data, i)
	}
}

// gap is the real time until the next key.
func (b *bot) gap() time.Duration {
	ms := b.meanGap
	switch b.kind {
	case metronome:
	case clockLiar:
		ms = b.humanGap(b.meanGap / 2)
	default:
		ms = b.humanGap(b.meanGap)
	}
	return time.Duration(ms * float64(time.Millisecond))
}

func (b *bot) humanGap(mean float64) float64 {
	mu := math.Log(mean) - humanSigma*humanSigma/2
	return math.Exp(mu + humanSigma*rand.NormFloat64())
}

func (b *bot) join(ctx context.Context, name string) error {
	w := protocol.NewWriter(protocol.CJoin, 24)
	w.U8(protocol.ModeQuick)
	w.Str8(name)
	w.Str8("")
	return b.conn.Write(ctx, websocket.MessageBinary, w.B)
}

func (b *bot) handle(ctx context.Context, data []byte, i int) {
	rd := protocol.NewReader(data[1:])
	switch data[0] {
	case protocol.SWelcome:
		b.mu.Lock()
		b.id = rd.U8()
		b.mu.Unlock()
	case protocol.SRoundStart:
		rd.U8()
		countdown := time.Duration(rd.U16()) * time.Millisecond
		rd.U16()
		text := rd.Str16()
		b.mu.Lock()
		b.text, b.pos, b.typing, b.queue, b.lastMs = text, 0, true, nil, 0
		b.nextAt = time.Now().Add(countdown).Add(b.gap())
		b.mu.Unlock()
	case protocol.SRoundEnd:
		rd.U8()
		n := int(rd.U8())
		b.mu.Lock()
		b.typing = false
		for k := 0; k < n; k++ {
			id := rd.U8()
			rd.U16()
			rd.U16()
			if elim := rd.U8(); id == b.id && elim == 1 {
				b.text = "" // eliminated: spectate until game over
			}
		}
		b.mu.Unlock()
	case protocol.SDisqualified:
		if b.kind == honest {
			dqHonest.Add(1)
		} else {
			dqCheater.Add(1)
		}
		b.mu.Lock()
		b.typing, b.text = false, ""
		b.mu.Unlock()
	case protocol.SGameOver:
		gamesDone.Add(1)
		b.mu.Lock()
		b.typing, b.text = false, ""
		b.mu.Unlock()
		go func() {
			time.Sleep(time.Duration(500+rand.IntN(1500)) * time.Millisecond)
			b.join(ctx, fmt.Sprintf("bot%d", i))
		}()
	case protocol.SPong:
		sentMicros := rd.U32()
		rtt := time.Duration(uint32(time.Now().UnixMicro())-sentMicros) * time.Microsecond
		rttMu.Lock()
		rtts = append(rtts, rtt)
		rttMu.Unlock()
	case protocol.SError:
		serverErrs.Add(1)
	}
}

func (b *bot) typeLoop(ctx context.Context) {
	t := time.NewTicker(*batchEvery)
	defer t.Stop()
	lastPing := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if now.Sub(lastPing) >= time.Second {
				lastPing = now
				w := protocol.NewWriter(protocol.CPing, 5)
				w.U32(uint32(now.UnixMicro())) // wraps every ~71 minutes; fine for RTTs
				if b.conn.Write(ctx, websocket.MessageBinary, w.B) != nil {
					return
				}
			}
			if msg := b.nextBatch(now); msg != nil {
				if b.conn.Write(ctx, websocket.MessageBinary, msg) != nil {
					return
				}
			}
		}
	}
}

// nextBatch returns every key that came due since the last batch. Each key
// reports the gap since the previous one the way the web client does: as the
// difference of rounded timestamps, so the gaps add up to real time. The
// clock liar reports twice the real gap.
func (b *bot) nextBatch(now time.Time) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.typing || b.text == "" {
		return nil
	}
	keys := make([]protocol.Key, 0, 16)
	for len(keys) < protocol.MaxKeysPerBatch && !b.nextAt.After(now) {
		if len(b.queue) == 0 {
			if b.pos >= len(b.text) {
				break
			}
			if rand.Float64() < *errRate {
				b.queue = append(b.queue, queued{'#', false}, queued{protocol.Backspace, false})
			}
			b.queue = append(b.queue, queued{b.text[b.pos], true})
		}
		q := b.queue[0]
		b.queue = b.queue[1:]

		ms := (b.nextAt.UnixNano() + 500_000) / 1_000_000
		var dt int64
		if b.lastMs != 0 {
			dt = ms - b.lastMs
		}
		b.lastMs = ms
		if b.kind == clockLiar {
			dt *= 2
		}
		keys = append(keys, protocol.Key{DtMs: uint16(min(dt, 65535)), Char: q.char})
		if q.advance {
			b.pos++
		}
		b.nextAt = b.nextAt.Add(b.gap())
	}
	if len(keys) == 0 {
		return nil
	}
	keysOut.Add(int64(len(keys)))
	w := protocol.NewWriter(protocol.CKeys, 2+len(keys)*3)
	w.U8(uint8(len(keys)))
	for _, k := range keys {
		w.U16(k.DtMs)
		w.U8(k.Char)
	}
	return w.B
}
