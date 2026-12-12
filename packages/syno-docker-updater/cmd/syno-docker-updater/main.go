package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"syno-docker-updater/internal/config"
	"syno-docker-updater/internal/executor"
	"syno-docker-updater/internal/scheduler"
	"syno-docker-updater/internal/server"
)

const defaultHelperSock = "/var/run/syno-docker-updater/helper.sock"

func main() {
	if len(os.Args) < 2 {
		runServe(nil)
		return
	}
	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:])
	case "helper":
		runHelper(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Printf("SynoDockerUpdater %s\n", server.AppVersion)
	default:
		// If flags are passed directly without subcommand, treat as serve
		if len(os.Args[1]) > 0 && os.Args[1][0] == '-' {
			runServe(os.Args[1:])
			return
		}
		fmt.Fprintf(os.Stderr, "Usage: %s <serve|helper|version> [flags]\n", os.Args[0])
		os.Exit(1)
	}
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":9878", "HTTP listen address")
	dataDir := fs.String("data", "./data", "Data directory for config and history")
	helperSock := fs.String("helper-sock", defaultHelperSock, "Unix socket path for root helper (used when non-root)")
	forceDirect := fs.Bool("direct", false, "Force direct docker.sock execution even when non-root")
	_ = fs.Parse(args)

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init store failed: %v", err)
	}

	var execImpl executor.Executor
	if os.Geteuid() == 0 || *forceDirect {
		log.Printf("[mode] Direct Root/Socket Executor (uid=%d)", os.Geteuid())
		execImpl = executor.NewDirectExecutor()
	} else {
		log.Printf("[mode] SPK Unprivileged Mode -> Root Helper Unix Socket (%s, uid=%d)", *helperSock, os.Geteuid())
		execImpl = executor.NewHelperClient(*helperSock)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	sched := scheduler.New(store, execImpl)
	sched.Start(ctx)

	srv := server.New(store, execImpl, sched)
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	log.Printf("SynoDockerUpdater %s listening on %s (data=%s)", server.AppVersion, *addr, *dataDir)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server error: %v", err)
	}
}

func runHelper(args []string) {
	fs := flag.NewFlagSet("helper", flag.ExitOnError)
	sock := fs.String("sock", defaultHelperSock, "Unix socket path to listen on")
	group := fs.String("group", "SynoDockerUpdater", "Group name allowed to access the helper socket")
	_ = fs.Parse(args)

	if os.Geteuid() != 0 {
		log.Printf("[helper] warning: running without root (uid=%d); docker.sock or synowebapi may be denied", os.Geteuid())
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hs := &executor.HelperServer{
		SocketPath:  *sock,
		SocketGroup: *group,
		Direct:      executor.NewDirectExecutor(),
	}
	log.Printf("SynoDockerUpdater root helper %s listening on unix://%s (group=%s)", server.AppVersion, *sock, *group)
	if err := hs.ListenAndServe(ctx); err != nil {
		log.Fatalf("helper server error: %v", err)
	}
}
