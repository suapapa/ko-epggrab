package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/suapapa/ko-epggrab/internal/config"
	"github.com/suapapa/ko-epggrab/internal/epg"
	"github.com/suapapa/ko-epggrab/internal/epg/providers"
	"github.com/suapapa/ko-epggrab/internal/scheduler"
	"github.com/suapapa/ko-epggrab/internal/server"
)

//go:embed web/index.html web/style.css web/app.js
var webContent embed.FS

func main() {
	paths := config.LoadPathsFromEnv()
	for _, p := range []string{paths.ConfigPath, paths.ChannelsCachePath, paths.XMLTVPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			log.Fatalf("fail to create directory for %s: %v", p, err)
		}
	}

	cm, err := config.NewManager(paths)
	if err != nil {
		log.Fatalf("fail to init config: %v", err)
	}

	logs := scheduler.NewLogBuffer(scheduler.DefaultLogBufferLines)
	engine := epg.NewEngine(providers.All()...)
	sched := scheduler.New(cm, engine, logs)

	if err := sched.Start(); err != nil {
		log.Fatalf("fail to start scheduler: %v", err)
	}
	defer sched.Stop()

	// Auto-fetch channels on first boot when channel cache is missing/empty.
	if st, err := os.Stat(paths.ChannelsCachePath); err != nil || st.Size() == 0 {
		log.Println("channel cache missing; triggering initial fetch")
		go func() {
			if err := sched.FetchChannels(); err != nil {
				log.Printf("initial channel fetch failed: %v", err)
			}
		}()
	}

	subWeb, err := fs.Sub(webContent, "web")
	if err != nil {
		log.Fatalf("embed web fs: %v", err)
	}

	srv := server.New(cm, sched, logs, subWeb)
	httpServer := &http.Server{
		Addr:              paths.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("ko-epggrab (Pure Go) listening on %s (config: %s)", paths.HTTPAddr, paths.ConfigPath)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("received %v, shutting down...", sig)
	_ = httpServer.Close()
}
