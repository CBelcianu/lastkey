// Command gamenode runs one game node: it holds WebSocket connections and
// runs matches in memory.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof on http.DefaultServeMux
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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
	flag.Parse()

	cfg := game.DefaultConfig()
	cfg.QuickFillWait = *fillWait
	cfg.RoundDuration = *roundLen
	hub := game.NewHub(cfg)

	srv := &server.Server{Hub: hub, OriginPatterns: splitList(*origins)}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", srv.HandleWS)

	// Games are saved and rated only with a database. Without one (not
	// configured, or unreachable at startup) everything else still works.
	pool := openDatabase(os.Getenv("DATABASE_URL"))
	var rec *results.Recorder
	if pool != nil {
		rec = results.New(pool)
		hub.OnResult = rec.Record
		mux.Handle("/api/", rec.Handler())
	} else {
		mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":"game history is not available on this server"}`))
		})
	}

	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		game.GlobalStats().WriteText(w)
		if rec != nil {
			rec.WriteMetrics(w)
		}
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	if *static != "" {
		mux.Handle("/", http.FileServer(http.Dir(*static)))
	}

	if *pprofAddr != "" {
		go func() {
			log.Printf("pprof on http://%s/debug/pprof/", *pprofAddr)
			log.Println(http.ListenAndServe(*pprofAddr, nil))
		}()
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("game node listening on %s", ln.Addr())
	httpSrv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx)
	if rec != nil {
		rec.Close() // saves games already finished
		pool.Close()
	}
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
