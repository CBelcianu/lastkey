package server

import (
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LimitConfig says how much one IP address may do. Homes, schools and mobile
// networks put many players behind one address, so the limits are far above
// what a room full of them needs, and only stop floods.
type LimitConfig struct {
	Connections int  // game connections open at once
	Requests    Rate // calls to /ws, /api/ and /auth/
	Joins       Rate // joins on open connections: rooms, lobbies and practice runs
}

// Rate allows Burst events at once, and one more every Every after that.
type Rate struct {
	Every time.Duration
	Burst int
}

func DefaultLimits() LimitConfig {
	return LimitConfig{
		Connections: 50,
		Requests:    Rate{Every: 50 * time.Millisecond, Burst: 200},
		Joins:       Rate{Every: 200 * time.Millisecond, Burst: 60},
	}
}

const (
	msgTooManyRequests    = "too many requests, try again in a moment"
	msgTooManyJoins       = "too many games joined at once, try again in a moment"
	msgTooManyConnections = "too many players are connected from your network"
)

// sweepEvery is how often addresses that have gone quiet are forgotten.
const sweepEvery = time.Minute

// Limits enforces a LimitConfig. It keeps addresses in memory only, while
// they are connected or were active in the last minute or so, and never logs
// them: the privacy notice promises both.
//
// It is asked when a player connects or joins, never per keystroke. A nil
// *Limits allows everything.
type Limits struct {
	cfg LimitConfig
	now func() time.Time

	mu      sync.Mutex
	callers map[netip.Addr]*caller
	swept   time.Time

	refusedRequests, refusedJoins, refusedConnections atomic.Uint64
}

// caller is what one address has used.
type caller struct {
	connections     int
	requests, joins bucket
}

func NewLimits(cfg LimitConfig) *Limits {
	return &Limits{cfg: cfg, now: time.Now, callers: make(map[netip.Addr]*caller)}
}

// Handler refuses requests over the limit with 429 Too Many Requests, and
// passes the rest to next. Pages and assets are cheap and aren't limited.
func (l *Limits) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p != "/ws" && !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/auth/") {
			next.ServeHTTP(w, r)
			return
		}
		if !l.request(callerAddr(r)) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprintf(w, `{"error":%q}`, msgTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *Limits) request(a netip.Addr) bool {
	return l.use(a, &l.refusedRequests, func(c *caller, now time.Time) bool { return c.requests.take(l.cfg.Requests, now) })
}

// join reports whether a may join another game now.
func (l *Limits) join(a netip.Addr) bool {
	if l == nil {
		return true
	}
	return l.use(a, &l.refusedJoins, func(c *caller, now time.Time) bool { return c.joins.take(l.cfg.Joins, now) })
}

// connect reports whether a may open another game connection. If so, call
// disconnect once it closes.
func (l *Limits) connect(a netip.Addr) (disconnect func(), ok bool) {
	if l == nil || !a.IsValid() {
		return func() {}, true
	}
	ok = l.use(a, &l.refusedConnections, func(c *caller, _ time.Time) bool {
		if c.connections >= l.cfg.Connections {
			return false
		}
		c.connections++
		return true
	})
	if !ok {
		return nil, false
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.callers[a].connections-- // still there: connected callers aren't swept
	}, true
}

// use runs take on a's usage and counts a refusal. The zero Addr is never
// limited.
func (l *Limits) use(a netip.Addr, refused *atomic.Uint64, take func(*caller, time.Time) bool) bool {
	if !a.IsValid() {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) >= sweepEvery {
		l.swept = now
		for a, c := range l.callers {
			if c.connections == 0 && !c.requests.full.After(now) && !c.joins.full.After(now) {
				delete(l.callers, a) // the same as an address never seen
			}
		}
	}
	c := l.callers[a]
	if c == nil {
		c = &caller{}
		l.callers[a] = c
	}
	if take(c, now) {
		return true
	}
	refused.Add(1)
	return false
}

// bucket is a token bucket, kept as the time at which it is full again. The
// zero bucket is full.
type bucket struct{ full time.Time }

// take uses up one event, if r allows one now.
func (b *bucket) take(r Rate, now time.Time) bool {
	full := b.full
	if full.Before(now) {
		full = now
	}
	full = full.Add(r.Every)
	if full.Sub(now) > time.Duration(r.Burst)*r.Every {
		return false
	}
	b.full = full
	return true
}

// WriteMetrics writes how often each limit was hit, in Prometheus text format.
func (l *Limits) WriteMetrics(w io.Writer) {
	fmt.Fprintf(w, "lastkey_limited_total{limit=\"requests\"} %d\n", l.refusedRequests.Load())
	fmt.Fprintf(w, "lastkey_limited_total{limit=\"joins\"} %d\n", l.refusedJoins.Load())
	fmt.Fprintf(w, "lastkey_limited_total{limit=\"connections\"} %d\n", l.refusedConnections.Load())
}

// callerAddr is the address to limit r by, or the zero Addr for a program on
// this machine (health checks, the load generator), which isn't limited.
//
// Caddy runs on this machine and puts the player's address last in
// X-Forwarded-For. The header counts only on requests from this machine:
// anyone else could write what they like in it.
//
// An IPv6 customer gets at least a /64 to pick addresses from, so the whole
// /64 counts as one address.
func callerAddr(r *http.Request) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := peer.Addr().Unmap()
	if addr.IsLoopback() {
		forwarded := r.Header.Values("X-Forwarded-For")
		if len(forwarded) == 0 {
			return netip.Addr{}
		}
		last := forwarded[len(forwarded)-1]
		last = strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])
		if a, err := netip.ParseAddr(last); err == nil {
			addr = a.Unmap()
		} // else limit by the proxy's own address rather than not at all
	}
	if addr.Is6() {
		if p, err := addr.WithZone("").Prefix(64); err == nil {
			addr = p.Addr()
		}
	}
	return addr
}
