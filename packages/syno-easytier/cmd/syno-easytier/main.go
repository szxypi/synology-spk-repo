package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"syno-easytier/internal/config"
	"syno-easytier/internal/easytier"
	"syno-easytier/internal/monitor"
	"syno-easytier/internal/server"
	"syno-easytier/internal/supervisor"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("SynoEasyTier %s\n", server.AppVersion)
		return
	}

	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("syno-easytier", flag.ExitOnError)
	addr := fs.String("addr", ":9879", "HTTP listen address")
	dataDir := fs.String("data", "./data", "Persistent data directory")
	coreBin := fs.String("core-bin", "", "Path to easytier-core binary")
	cliBin := fs.String("cli-bin", "", "Path to easytier-cli binary")
	_ = fs.Parse(args)

	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)

	resolvedCore := *coreBin
	if resolvedCore == "" {
		resolvedCore = filepath.Join(exeDir, "easytier-core")
	}
	resolvedCLI := *cliBin
	if resolvedCLI == "" {
		resolvedCLI = filepath.Join(exeDir, "easytier-cli")
	}

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init store failed: %v", err)
	}

	// Ensure at least one starter template instance exists on first boot (stopped by default until configured)
	if list, err := store.ListInstances(); err == nil && len(list) == 0 {
		if _, err := store.CreateInstance(config.InstanceMeta{
			ID:          "default",
			Name:        "默认实例",
			Description: "初始默认模板，请编辑配置后启动",
			AutoStart:   false,
		}, ""); err != nil {
			log.Printf("create starter instance failed: %v", err)
		}
	}

	client := easytier.NewClient(resolvedCore, resolvedCLI)
	sup := supervisor.New(store, client)
	mon := monitor.New(store, sup, client)
	srv := server.New(store, sup, mon, client)

	sup.StartAutoInstances()
	mon.Start()

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("SynoEasyTier v%s listening on %s (data=%s, core=%s, cli=%s)",
			server.AppVersion, *addr, *dataDir, resolvedCore, resolvedCLI)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down...", sig)
	case err := <-errCh:
		log.Printf("http server error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	mon.Stop()
	sup.StopAll()
	log.Printf("SynoEasyTier exited cleanly")
}
