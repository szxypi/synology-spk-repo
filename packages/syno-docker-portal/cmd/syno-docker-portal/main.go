package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"syno-docker-portal/internal/config"
	"syno-docker-portal/internal/server"
)

const version = "1.0.0"

func main() {
	addr := flag.String("addr", ":19880", "HTTP listen address")
	dataDir := flag.String("data", "./data", "Persistent data directory")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		log.Printf("syno-docker-portal v%s", version)
		return
	}

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init config store: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.New(store),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("SynoDockerPortal v%s listening on %s (data=%s)", version, *addr, *dataDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("Shutting down SynoDockerPortal...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
		os.Exit(1)
	}
}
