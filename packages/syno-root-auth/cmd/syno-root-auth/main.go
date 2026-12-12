package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"syno-root-auth/internal/cgi"
	"syno-root-auth/internal/client"
	"syno-root-auth/internal/daemon"
	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/server"
	"syno-root-auth/internal/store"
)

func main() {
	// If invoked via symlink named "syno-root-exec", automatically dispatch to exec subcommand.
	if filepath.Base(os.Args[0]) == "syno-root-exec" {
		os.Exit(runExec(os.Args[1:]))
	}

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		os.Exit(runServe(os.Args[2:]))
	case "daemon":
		os.Exit(runDaemon(os.Args[2:]))
	case "exec":
		os.Exit(runExec(os.Args[2:]))
	case "cgi":
		os.Exit(runCGI(os.Args[2:]))
	case "set-password":
		os.Exit(runSetPassword(os.Args[2:]))
	case "version", "-v", "--version":
		fmt.Printf("syno-root-auth %s\n", protocol.Version)
	default:
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `SynoRootAuth v%s - 群晖 DSM 7.x Root 授权中心

用法:
  syno-root-auth serve [flags]        启动 Web 管理面板（以非 root 套件用户运行）
  syno-root-auth daemon [flags]       启动 Root 授权守护进程（以 root 身份由 systemd 运行）
  syno-root-auth exec [flags] -- CMD  通过统一 Root Broker 代理申请执行 Root 命令（支持 syno-root-exec 软链）
  syno-root-auth cgi [flags]          DSM 内嵌窗口 CGI 反向代理（由 /webman/3rdparty/SynoRootAuth/index.cgi 调用）
  syno-root-auth set-password [flags] 设置/重置独立 Web 管理密码
  syno-root-auth version              显示版本信息
`, protocol.Version)
}

func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", protocol.DefaultListenAddr, "HTTP listen address")
	dataDir := fs.String("data", "/var/packages/SynoRootAuth/var", "Web UI state directory")
	adminSock := fs.String("admin-sock", protocol.DefaultAdminSock, "Root daemon admin unix socket path")
	bootstrapCmd := fs.String("bootstrap-cmd", "/var/packages/SynoRootAuth/target/scripts/bootstrap-root.sh", "Bootstrap script path")
	_ = fs.Parse(args)

	srv, err := server.New(server.Config{
		ListenAddr:   *addr,
		DataDir:      *dataDir,
		AdminSock:    *adminSock,
		BootstrapCmd: *bootstrapCmd,
	})
	if err != nil {
		log.Fatalf("init web server failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Printf("SynoRootAuth Web UI v%s listening on %s (admin-sock=%s)", protocol.Version, *addr, *adminSock)
	if err := srv.ListenAndServe(ctx); err != nil {
		log.Fatalf("web server exited with error: %v", err)
	}
	return 0
}

func runDaemon(args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	adminSock := fs.String("admin-sock", protocol.DefaultAdminSock, "Admin unix socket path")
	brokerSock := fs.String("broker-sock", protocol.DefaultBrokerSock, "Broker unix socket path")
	adminGroup := fs.String("admin-group", "SynoRootAuth", "Allowed DSM package group/user for admin.sock")
	stateDir := fs.String("state", protocol.DefaultStateDir, "Root daemon persistent state directory")
	runBoot := fs.Bool("run-boot", true, "Run approved boot scripts and watchdog reconcile on startup")
	_ = fs.Parse(args)

	if os.Geteuid() != 0 {
		log.Printf("WARNING: syno-root-auth daemon is running as non-root uid=%d (most privileged ops require root)", os.Geteuid())
	}

	d, err := daemon.New(daemon.Config{
		AdminSock:      *adminSock,
		BrokerSock:     *brokerSock,
		AdminGroup:     *adminGroup,
		StateDir:       *stateDir,
		RunBootOnStart: *runBoot,
	})
	if err != nil {
		log.Fatalf("init root daemon failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Printf("SynoRootAuth Root Daemon v%s starting (admin=%s broker=%s state=%s)", protocol.Version, *adminSock, *brokerSock, *stateDir)
	if err := d.Start(ctx); err != nil {
		log.Fatalf("daemon exited with error: %v", err)
	}
	return 0
}

func runExec(args []string) int {
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	sock := fs.String("sock", protocol.DefaultBrokerSock, "Broker unix socket path")
	reason := fs.String("reason", "", "Human-readable reason shown in approval UI")
	workDir := fs.String("workdir", "", "Working directory for executed command")
	timeoutSec := fs.Int("timeout", 30, "Command execution timeout in seconds")
	waitSec := fs.Int("wait", 60, "Max seconds to wait for admin interactive approval")
	readStdin := fs.Bool("stdin", false, "Read stdin and pass to command")
	statusOnly := fs.Bool("status", false, "Print caller identity and broker policy status as JSON")
	jsonOut := fs.Bool("json", false, "Output structured JSON response")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	c := client.NewBrokerClient(*sock)
	ctx := context.Background()

	if *statusOnly {
		st, err := c.Status(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %v\n", err)
			return 1
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return 0
	}

	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fmt.Fprintf(os.Stderr, "用法: syno-root-exec [--reason \"说明\"] [--timeout 30] [--wait 60] -- <command> [args...]\n")
		return 2
	}

	var stdinStr string
	if *readStdin {
		raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 512*1024))
		stdinStr = string(raw)
	}

	resp, err := c.Exec(ctx, protocol.BrokerExecRequest{
		Command:         cmdArgs[0],
		Args:            cmdArgs[1:],
		Stdin:           stdinStr,
		WorkDir:         *workDir,
		Reason:          *reason,
		TimeoutSec:      *timeoutSec,
		WaitApprovalSec: *waitSec,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "syno-root-exec 错误: %v\n", err)
		return 1
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		if !resp.Allowed {
			return 126
		}
		return resp.ExitCode
	}

	if !resp.Allowed {
		fmt.Fprintf(os.Stderr, "[SynoRootAuth 拒绝/%s] %s\n", resp.Status, resp.Message)
		return 126
	}
	if resp.Stdout != "" {
		_, _ = os.Stdout.WriteString(resp.Stdout)
	}
	if resp.Stderr != "" {
		_, _ = os.Stderr.WriteString(resp.Stderr)
	}
	return resp.ExitCode
}

func runCGI(args []string) int {
	fs := flag.NewFlagSet("cgi", flag.ContinueOnError)
	target := fs.String("target", "http://127.0.0.1:9880", "Local SynoRootAuth web server URL")
	_ = fs.Parse(args)
	if err := cgiproxy.Serve(*target); err != nil {
		fmt.Fprintf(os.Stderr, "cgi serve error: %v\n", err)
		return 1
	}
	return 0
}

func runSetPassword(args []string) int {
	fs := flag.NewFlagSet("set-password", flag.ExitOnError)
	dataDir := fs.String("data", "/var/packages/SynoRootAuth/var", "Web UI state directory")
	password := fs.String("password", "", "New admin password (min 8 chars)")
	_ = fs.Parse(args)

	pw := strings.TrimSpace(*password)
	if pw == "" {
		fmt.Fprintf(os.Stderr, "错误: 请通过 -password 参数指定至少 8 位的新密码\n")
		return 2
	}
	as, err := store.NewAuthStore(filepath.Join(*dataDir, "auth.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "打开认证配置失败: %v\n", err)
		return 1
	}
	if err := as.SetPassword(pw); err != nil {
		fmt.Fprintf(os.Stderr, "设置密码失败: %v\n", err)
		return 1
	}
	_ = os.Remove(filepath.Join(*dataDir, "setup.token"))
	fmt.Println("SynoRootAuth 独立管理密码已更新。")
	return 0
}
