// Command loadbot simulates many typists playing quick-play games against a
// game node, and reports throughput and round-trip latency through the room
// loop (ping -> room goroutine -> pong).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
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
)

var (
	connected   atomic.Int64
	connectErrs atomic.Int64
	gamesDone   atomic.Int64
	msgsIn      atomic.Int64
	bytesIn     atomic.Int64
	keysOut     atomic.Int64
	serverErrs  atomic.Int64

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
			go func(i int) { defer wg.Done(); runBot(ctx, i, wpm) }(i)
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
	fmt.Printf("[%5.0fs] conns=%d connErr=%d games=%d srvErr=%d | in %.0f msg/s %.1f KB/s | keys out %.0f/s | rtt p50=%v p99=%v max=%v (n=%d)\n",
		elapsed.Seconds(), connected.Load(), connectErrs.Load(), gamesDone.Load(), serverErrs.Load(),
		msgsPerSec, bytesPerSec/1024, keysPerSec,
		pct(0.5).Round(time.Microsecond), pct(0.99).Round(time.Microsecond), pct(1).Round(time.Microsecond), len(sample))
}

// bot is one simulated player.
type bot struct {
	conn *websocket.Conn
	cps  float64 // characters per second

	mu      sync.Mutex
	id      uint8
	text    string
	pos     int // characters typed correctly so far
	startAt time.Time
	typing  bool
	lastKey time.Time
}

func runBot(ctx context.Context, i int, wpm float64) {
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

	b := &bot{conn: conn, cps: wpm * 5 / 60}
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
		b.text, b.pos, b.typing = text, 0, true
		b.startAt = time.Now().Add(countdown)
		b.lastKey = b.startAt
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

// nextBatch returns the keys this bot would have typed since the last batch.
func (b *bot) nextBatch(now time.Time) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.typing || b.text == "" || now.Before(b.startAt) {
		return nil
	}
	target := min(int(now.Sub(b.startAt).Seconds()*b.cps), len(b.text))
	if target <= b.pos {
		return nil
	}
	keys := make([]protocol.Key, 0, 16)
	gap := uint16(1000 / b.cps)
	for b.pos < target && len(keys) < protocol.MaxKeysPerBatch-3 {
		if rand.Float64() < *errRate {
			keys = append(keys, protocol.Key{DtMs: gap, Char: '#'}, protocol.Key{DtMs: gap, Char: protocol.Backspace})
		}
		keys = append(keys, protocol.Key{DtMs: gap, Char: b.text[b.pos]})
		b.pos++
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
