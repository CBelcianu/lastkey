// Command gamenode runs one game node: it holds WebSocket connections and
// runs matches in memory.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof on http.DefaultServeMux
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/CBelcianu/lastkey/server/internal/accounts"
	"github.com/CBelcianu/lastkey/server/internal/db"
	"github.com/CBelcianu/lastkey/server/internal/game"
	_ "github.com/CBelcianu/lastkey/server/internal/rating/modes" // registers the game modes
	"github.com/CBelcianu/lastkey/server/internal/results"
	"github.com/CBelcianu/lastkey/server/internal/server"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbConnectTimeout bounds how long startup waits for the database (Neon may
// be waking up) before running without it.
const dbConnectTimeout = 30 * time.Second

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	pprofAddr := flag.String("pprof", "localhost:6060", "pprof listen address (empty to disable)")
	static := flag.String("static", "", "directory with the built web client to serve (optional)")
	origins := flag.String("origins", "localhost:*,127.0.0.1:*", "comma-separated extra allowed WebSocket origins")
	fillWait := flag.Duration("fill-wait", 10*time.Second, "quick play: how long a lobby waits for more players")
	roundLen := flag.Duration("round", 20*time.Second, "length of one round")
	handoff := flag.Duration("handoff", 0, "let a newer game node on the same address take over: share the port with it, and when stopped, "+
		"finish the games being played for up to this long (0: stop at once)")
	flag.Parse()

	royale, duel := game.DefaultConfig(), game.DuelConfig()
	royale.QuickFillWait = *fillWait
	royale.RoundDuration, duel.RoundDuration = *roundLen, *roundLen
	hub := game.NewHub(royale, duel)

	limits := server.NewLimits(server.DefaultLimits())
	srv := &server.Server{Hub: hub, OriginPatterns: splitList(*origins), Limits: limits}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", srv.HandleWS)

	mux.HandleFunc("GET /api/practice", server.PracticeLengths)

	// Games are saved and rated only with a database. Without one (not
	// configured, or unreachable at startup) everything else still works.
	pool := openDatabase(os.Getenv("DATABASE_URL"))
	var rec *results.Recorder
	if pool != nil {
		rec = results.New(pool)
		hub.OnResult = rec.Record
		hub.OnPractice = rec.RecordPractice
		srv.Rating = rec.Rating
		mux.Handle("/api/", rec.Handler())
	} else {
		mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"game history is not available on this server"}`))
		})
	}

	// Sign-in needs the database and a Google OAuth client. Without them,
	// everyone plays as a guest.
	if acc := openAccounts(pool, rec); acc != nil {
		srv.Identify = func(r *http.Request) (int64, string) {
			u := acc.Identify(r)
			return u.ID, u.Username
		}
		h := acc.Handler()
		mux.Handle("/auth/", h)
		mux.Handle("/api/me", h)
		mux.Handle("/api/me/", h)
	} else {
		mux.HandleFunc("/auth/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/?signin=unavailable", http.StatusFound)
		})
		mux.HandleFunc("/api/me", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"sign-in is not available on this server"}`))
		})
	}

	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		game.GlobalStats().WriteText(w)
		limits.WriteMetrics(w)
		if rec != nil {
			rec.WriteMetrics(w)
		}
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	if *static != "" {
		mux.Handle("/", server.Static(*static))
	}

	if *pprofAddr != "" {
		go func() {
			log.Printf("pprof on http://%s/debug/pprof/", *pprofAddr)
			ln, err := listen(*pprofAddr, *handoff > 0)
			if err == nil {
				err = http.Serve(ln, nil)
			}
			log.Println(err)
		}()
	}

	ln, err := listen(*addr, *handoff > 0)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("game node listening on %s", ln.Addr())
	httpSrv := &http.Server{Handler: limits.Handler(mux), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	if err := notifyReady(); err != nil {
		log.Printf("could not tell systemd the game node is ready: %v", err)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx) // new connections go to the next node from here on
	if *handoff > 0 {
		log.Println("finishing the games being played")
		drain, stop := context.WithTimeout(context.Background(), *handoff)
		go func() {
			<-sig // asked again: don't wait any longer
			stop()
		}()
		srv.Drain(drain)
		stop()
		log.Println("stopped")
	}
	if rec != nil {
		rec.Close() // saves games already finished
		pool.Close()
	}
}

// openAccounts sets up Google sign-in from the environment, or returns nil
// (and logs why) to run with guests only:
//
//	PUBLIC_URL            where players reach the game, e.g. https://lastkeygame.com
//	GOOGLE_CLIENT_ID      the Google OAuth client
//	GOOGLE_CLIENT_SECRET
//	SESSION_KEY           32+ random bytes, e.g. from: openssl rand -base64 48
func openAccounts(pool *pgxpool.Pool, rec *results.Recorder) *accounts.Accounts {
	if pool == nil {
		return nil
	}
	if os.Getenv("GOOGLE_CLIENT_ID") == "" {
		log.Println("GOOGLE_CLIENT_ID not set: sign-in is off, everyone plays as a guest")
		return nil
	}
	acc, err := accounts.New(pool, accounts.Config{
		PublicURL:          os.Getenv("PUBLIC_URL"),
		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		SessionKey:         []byte(os.Getenv("SESSION_KEY")),
		Eraser:             rec, // a deleted player's name leaves their saved games
	})
	if err != nil {
		log.Printf("sign-in is off: %v", err)
		return nil
	}
	log.Println("sign-in with Google is on")
	return acc
}

// openDatabase connects and migrates, or returns nil (and logs why) to run
// without a database.
func openDatabase(url string) *pgxpool.Pool {
	if url == "" {
		log.Println("DATABASE_URL not set: games are not saved or rated")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbConnectTimeout)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err != nil {
		log.Printf("database unavailable, games are not saved or rated: %v", err)
		return nil
	}
	log.Println("database connected; saving games")
	return pool
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
