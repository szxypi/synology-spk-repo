package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"syno-pve-backup/internal/auth"
	"syno-pve-backup/internal/backup"
	"syno-pve-backup/internal/config"
	"syno-pve-backup/internal/pve"
	"syno-pve-backup/internal/server"
)

const AppVersion = "1.0.0-0001"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		cmdServe(os.Args[2:])
	case "init-config":
		cmdInitConfig(os.Args[2:])
	case "backup-now":
		cmdBackupNow(os.Args[2:])
	case "list-backups":
		cmdListBackups(os.Args[2:])
	case "version":
		fmt.Println("SynoPVEBackup", AppVersion)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `SynoPVEBackup %s — 群晖 DSM 7.x Proxmox VE 虚拟机备份套件

用法:
  syno-pve-backup serve [-addr :9886] [-data DIR]
  syno-pve-backup init-config [-data DIR]
  syno-pve-backup backup-now -host IP [-ssh-port 22] [-ssh-user root] [-ssh-key PATH] -backup-dir DIR [-vmids 100,101 | -all] [-mode snapshot] [-compress zstd] [-keep 5] [-host-config]
  syno-pve-backup list-backups -backup-dir DIR
  syno-pve-backup version
`, AppVersion)
}

func cmdInitConfig(args []string) {
	fs := flag.NewFlagSet("init-config", flag.ExitOnError)
	dataDir := fs.String("data", ".", "套件数据目录")
	_ = fs.Parse(args)

	store, err := config.OpenStore(*dataDir)
	if err != nil {
		log.Fatalf("init-config open store: %v", err)
	}
	km, err := pve.NewKeyManager(*dataDir)
	if err != nil {
		log.Fatalf("init-config key manager: %v", err)
	}
	if _, err := km.EnsureKeypair(); err != nil {
		log.Printf("warning: ssh keypair init failed: %v", err)
	}
	// Apply DSM installation wizard env vars on fresh install
	backupDir := strings.TrimSpace(os.Getenv("wizard_backup_dir"))
	authEnabled := strings.EqualFold(os.Getenv("wizard_enable_dsm_auth"), "true")
	extOnly := strings.EqualFold(os.Getenv("wizard_auth_external_only"), "true")
	keepStr := strings.TrimSpace(os.Getenv("wizard_keep_count"))
	keep := 0
	if keepStr != "" {
		if n, err := strconv.Atoi(keepStr); err == nil && n > 0 {
			keep = n
		}
	}
	cur := store.Get()
	authCfg := cur.Auth
	if os.Getenv("SYNOPKG_PKG_STATUS") == "INSTALL" {
		authCfg.Enabled = authEnabled
		authCfg.ExternalOnly = extOnly
	}
	if err := store.UpdateSettings(backupDir, keep, authCfg); err != nil {
		log.Printf("warning: wizard settings not applied (using defaults): %v", err)
		_ = store.UpdateSettings("", keep, authCfg)
	}
	if _, err := auth.NewManager(*dataDir); err != nil {
		log.Fatalf("init-config auth manager: %v", err)
	}
	fmt.Println("SynoPVEBackup initialized:", *dataDir)
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", fmt.Sprintf(":%d", config.DefaultListenPort), "监听地址")
	dataDir := fs.String("data", ".", "套件数据目录")
	_ = fs.Parse(args)

	store, err := config.OpenStore(*dataDir)
	if err != nil {
		log.Fatalf("open config: %v", err)
	}
	km, err := pve.NewKeyManager(*dataDir)
	if err != nil {
		log.Fatalf("init ssh key manager: %v", err)
	}
	if _, err := km.EnsureKeypair(); err != nil {
		log.Printf("warning: ensure ssh keypair: %v", err)
	}
	authMgr, err := auth.NewManager(*dataDir)
	if err != nil {
		log.Fatalf("init auth manager: %v", err)
	}

	pveClient := pve.NewClient(km)
	engine := backup.NewEngine(store, pveClient)
	scheduler := backup.NewScheduler(store, engine)

	srv, err := server.New(AppVersion, store, authMgr, pveClient, engine)
	if err != nil {
		log.Fatalf("init server: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go scheduler.Run(ctx)

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shCtx)
	}()

	log.Printf("SynoPVEBackup %s listening on %s (data=%s, backup_dir=%s)", AppVersion, *addr, *dataDir, store.Get().BackupDir)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("listen: %v", err)
	}
}

func cmdBackupNow(args []string) {
	fs := flag.NewFlagSet("backup-now", flag.ExitOnError)
	dataDir := fs.String("data", "", "数据目录（默认临时目录）")
	host := fs.String("host", "", "PVE 主机 IP 或域名")
	name := fs.String("name", "pve", "节点显示名称")
	sshPort := fs.Int("ssh-port", 22, "SSH 端口")
	sshUser := fs.String("ssh-user", "root", "SSH 用户")
	sshKey := fs.String("ssh-key", "", "SSH 私钥路径")
	backupDir := fs.String("backup-dir", "", "备份输出目录")
	vmidsStr := fs.String("vmids", "", "逗号分隔的 VMID 列表")
	allVMs := fs.Bool("all", false, "备份全部非模板虚拟机/容器")
	mode := fs.String("mode", "snapshot", "备份模式: snapshot|suspend|stop")
	compress := fs.String("compress", "zstd", "压缩格式: zstd|gzip|lzo")
	keep := fs.Int("keep", 5, "保留份数")
	hostCfg := fs.Bool("host-config", false, "同时备份 PVE 宿主机配置")
	_ = fs.Parse(args)

	if *host == "" || *backupDir == "" {
		log.Fatalf("必须指定 -host 和 -backup-dir")
	}
	dir := *dataDir
	if dir == "" {
		tmp, err := os.MkdirTemp("", "synopve-cli-*")
		if err != nil {
			log.Fatalf("temp dir: %v", err)
		}
		defer os.RemoveAll(tmp)
		dir = tmp
	}
	store, err := config.OpenStore(dir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	if err := store.UpdateSettings(*backupDir, *keep, store.Get().Auth); err != nil {
		log.Fatalf("backup-dir invalid: %v", err)
	}
	node, err := store.UpsertNode(config.Node{
		ID:                "cli-node",
		Name:              *name,
		Host:              *host,
		SSHHost:           *host,
		SSHPort:           *sshPort,
		SSHUser:           *sshUser,
		SSHKeyPath:        *sshKey,
		DefaultMode:       *mode,
		DefaultCompress:   *compress,
		IncludeHostConfig: *hostCfg,
	}, false)
	if err != nil {
		log.Fatalf("node invalid: %v", err)
	}
	var vmids []int
	for _, part := range strings.Split(*vmidsStr, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.Atoi(part)
		if err != nil {
			log.Fatalf("invalid vmid %q: %v", part, err)
		}
		vmids = append(vmids, id)
	}
	if !*allVMs && len(vmids) == 0 && !*hostCfg {
		log.Fatalf("请指定 -all、-vmids 或 -host-config")
	}

	km, err := pve.NewKeyManager(dir)
	if err != nil {
		log.Fatalf("key manager: %v", err)
	}
	engine := backup.NewEngine(store, pve.NewClient(km))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	job, err := engine.RunBackupSync(ctx, backup.BackupRequest{
		NodeID:            node.ID,
		VMIDs:             vmids,
		AllVMs:            *allVMs,
		Mode:              *mode,
		Compress:          *compress,
		KeepCount:         *keep,
		IncludeHostConfig: *hostCfg,
		Trigger:           "cli",
	}, func(line string) {
		fmt.Println(line)
	})
	if err != nil {
		log.Fatalf("备份失败: %v", err)
	}
	fmt.Printf("OK: %s (artifacts=%v, bytes=%d, duration=%ds)\n", job.Message, job.Artifacts, job.BytesDone, job.DurationSec)
}

func cmdListBackups(args []string) {
	fs := flag.NewFlagSet("list-backups", flag.ExitOnError)
	backupDir := fs.String("backup-dir", "", "备份目录")
	_ = fs.Parse(args)
	if *backupDir == "" {
		log.Fatalf("必须指定 -backup-dir")
	}
	tmp, err := os.MkdirTemp("", "synopve-list-*")
	if err != nil {
		log.Fatalf("temp dir: %v", err)
	}
	defer os.RemoveAll(tmp)
	store, err := config.OpenStore(tmp)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	_ = store.UpdateSettings(*backupDir, 5, store.Get().Auth)
	km, _ := pve.NewKeyManager(tmp)
	engine := backup.NewEngine(store, pve.NewClient(km))
	items, err := engine.ListArchives()
	if err != nil {
		log.Fatalf("list: %v", err)
	}
	for _, it := range items {
		fmt.Printf("%s\t%d\t%s\t%s\t%s\n", it.Filename, it.SizeBytes, it.Kind, it.CreatedAt, it.SHA256)
	}
}
