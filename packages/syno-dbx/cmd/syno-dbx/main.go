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
	"strconv"
	"strings"
	"syscall"
	"time"

	"syno-dbx/internal/config"
	"syno-dbx/internal/server"
	"syno-dbx/internal/supervisor"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Printf("SynoDBX %s (DBX %s)\n", server.AppVersion, server.DBXVersion)
			return
		case "init-config":
			runInitConfig(os.Args[2:])
			return
		}
	}

	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("syno-dbx", flag.ExitOnError)
	addr := fs.String("addr", config.DefaultConsoleAddr, "Suite console HTTP listen address")
	dataDir := fs.String("data", "./data", "Persistent data directory")
	dbxBin := fs.String("dbx-bin", "", "Path to dbx-web-bin executable")
	_ = fs.Parse(args)

	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)

	resolvedDBX := strings.TrimSpace(*dbxBin)
	if resolvedDBX == "" {
		resolvedDBX = filepath.Join(exeDir, "dbx-web-bin")
	}

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init store failed: %v", err)
	}

	sup := supervisor.New(store, resolvedDBX)
	srv, err := server.New(store, sup)
	if err != nil {
		log.Fatalf("init server failed: %v", err)
	}

	sup.StartIfEnabled()

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("SynoDBX v%s console listening on %s (data=%s, dbx-bin=%s)",
			server.AppVersion, *addr, *dataDir, resolvedDBX)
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
	sup.Shutdown()
	log.Printf("SynoDBX exited cleanly")
}

// runInitConfig safely initializes config.json from DSM WIZARD_UIFILES environment variables
// during fresh installation without overwriting an existing config.json.
func runInitConfig(args []string) {
	fs := flag.NewFlagSet("init-config", flag.ExitOnError)
	dataDir := fs.String("data", "./data", "Persistent data directory")
	_ = fs.Parse(args)

	cfgPath := filepath.Join(*dataDir, "config.json")
	if _, err := os.Stat(cfgPath); err == nil {
		// Preserve existing settings across reinstall/upgrade.
		return
	}

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init-config store failed: %v", err)
	}

	cfg := config.DefaultSettings()
	if rawPort := strings.TrimSpace(os.Getenv("wizard_dbx_port")); rawPort != "" {
		if p, err := strconv.Atoi(rawPort); err == nil && p >= 1 && p <= 65535 && p != 9885 {
			cfg.DBX.Port = p
		}
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("wizard_single_port_mode")), "true") {
		cfg.DBX.BindAddr = "127.0.0.1"
		cfg.DBX.PublicBasePath = "/dbx"
	} else if bind := strings.TrimSpace(os.Getenv("wizard_dbx_bind")); bind == "127.0.0.1" || bind == "0.0.0.0" {
		cfg.DBX.BindAddr = bind
	}
	if pw := os.Getenv("wizard_dbx_password"); strings.TrimSpace(pw) != "" {
		cfg.DBX.Password = pw
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("wizard_dbx_disable_pw")), "true") {
		cfg.DBX.DisablePassword = true
	}
	if rawUpload := strings.TrimSpace(os.Getenv("wizard_dbx_upload_mb")); rawUpload != "" {
		if mb, err := strconv.Atoi(rawUpload); err == nil && mb >= 1 && mb <= 65536 {
			cfg.DBX.MaxUploadMB = mb
		}
	}
	if err := store.UpdateRaw(cfg); err != nil {
		log.Fatalf("init-config write failed: %v", err)
	}
}
