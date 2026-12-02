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

	"github.com/CBelcianu/lastkey/server/internal/game"
	"github.com/CBelcianu/lastkey/server/internal/server"
)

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
	hub.OnResult = func(res game.Result) {
		// Placeholder for the rating worker: in production, publish to a
		// queue (Redis stream, NATS, ...) instead of logging.
		_ = res
	}

	srv := &server.Server{Hub: hub, OriginPatterns: splitList(*origins)}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", srv.HandleWS)
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		game.GlobalStats().WriteText(w)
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

	httpSrv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("game node listening on %s", *addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
