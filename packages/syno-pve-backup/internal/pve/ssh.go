package pve

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"syno-pve-backup/internal/config"
)

var validStorageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type KeyManager struct {
	sshDir         string
	privateKeyPath string
	publicKeyPath  string
	knownHostsPath string
}

func NewKeyManager(dataDir string) (*KeyManager, error) {
	sshDir := filepath.Join(dataDir, "ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return nil, err
	}
	km := &KeyManager{
		sshDir:         sshDir,
		privateKeyPath: filepath.Join(sshDir, "id_ed25519"),
		publicKeyPath:  filepath.Join(sshDir, "id_ed25519.pub"),
		knownHostsPath: filepath.Join(sshDir, "known_hosts"),
	}
	return km, nil
}

func (km *KeyManager) PrivateKeyPath() string { return km.privateKeyPath }
func (km *KeyManager) KnownHostsPath() string { return km.knownHostsPath }

func (km *KeyManager) EnsureKeypair() (string, error) {
	if pub, err := os.ReadFile(km.publicKeyPath); err == nil && len(bytes.TrimSpace(pub)) > 0 {
		if _, err2 := os.Stat(km.privateKeyPath); err2 == nil {
			return strings.TrimSpace(string(pub)), nil
		}
	}
	if err := os.MkdirAll(km.sshDir, 0o700); err != nil {
		return "", err
	}
	_ = os.Remove(km.privateKeyPath)
	_ = os.Remove(km.publicKeyPath)
	cmd := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-C", "synopvebackup@synology", "-f", km.privateKeyPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("ssh-keygen 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	_ = os.Chmod(km.privateKeyPath, 0o600)
	_ = os.Chmod(km.publicKeyPath, 0o644)
	pub, err := os.ReadFile(km.publicKeyPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(pub)), nil
}

func (km *KeyManager) PublicKey() (string, error) {
	pub, err := os.ReadFile(km.publicKeyPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(pub)), nil
}

func (km *KeyManager) ImportPrivateKey(pemContent string) error {
	trimmed := strings.TrimSpace(pemContent)
	if !strings.Contains(trimmed, "BEGIN") || !strings.Contains(trimmed, "PRIVATE KEY") {
		return errors.New("私钥格式无效（需要 OpenSSH/PEM 私钥内容）")
	}
	if err := os.MkdirAll(km.sshDir, 0o700); err != nil {
		return err
	}
	tmp := km.privateKeyPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(trimmed+"\n"), 0o600); err != nil {
		return err
	}
	cmd := exec.Command("ssh-keygen", "-y", "-f", tmp)
	pub, err := cmd.Output()
	if err != nil {
		_ = os.Remove(tmp)
		return errors.New("无法解析私钥（请确认私钥未加密且格式正确）")
	}
	if err := os.Rename(tmp, km.privateKeyPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(km.privateKeyPath, 0o600)
	if err := os.WriteFile(km.publicKeyPath, []byte(strings.TrimSpace(string(pub))+" synopvebackup@synology\n"), 0o644); err != nil {
		return err
	}
	return nil
}

func (km *KeyManager) SSHArgs(node config.Node, remoteCmd string) []string {
	keyPath := strings.TrimSpace(node.SSHKeyPath)
	if keyPath == "" {
		keyPath = km.privateKeyPath
	}
	host := strings.TrimSpace(node.SSHHost)
	if host == "" {
		host = strings.TrimSpace(node.Host)
	}
	user := strings.TrimSpace(node.SSHUser)
	if user == "" {
		user = "root"
	}
	port := node.SSHPort
	if port <= 0 {
		port = 22
	}
	args := []string{
		"-i", keyPath,
		"-p", strconv.Itoa(port),
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=4",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile=" + km.knownHostsPath,
		"-o", "IdentitiesOnly=yes",
		user + "@" + host,
		remoteCmd,
	}
	return args
}

func (km *KeyManager) RunSSH(ctx context.Context, node config.Node, remoteCmd string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, "ssh", km.SSHArgs(node, remoteCmd)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func (km *KeyManager) TestSSH(ctx context.Context, node config.Node) (string, error) {
	out, errOut, err := km.RunSSH(ctx, node, "pveversion")
	if err != nil {
		msg := strings.TrimSpace(string(errOut))
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		return "", fmt.Errorf("SSH 连接失败: %v %s", err, msg)
	}
	return strings.TrimSpace(string(out)), nil
}

func BuildVzdumpCommand(vmid int, mode, compress string) (string, error) {
	if vmid <= 0 {
		return "", errors.New("无效的 VMID")
	}
	switch mode {
	case "snapshot", "suspend", "stop":
	default:
		return "", fmt.Errorf("不支持的备份模式: %s", mode)
	}
	switch compress {
	case "zstd", "gzip", "lzo":
	default:
		return "", fmt.Errorf("不支持的压缩格式: %s", compress)
	}
	return fmt.Sprintf("vzdump %d --mode %s --compress %s --stdout", vmid, mode, compress), nil
}

func BuildHostConfigCommand() string {
	return `tar -czf - --ignore-failed-read /etc/default/grub /etc/default/grub.d /etc/modules /etc/modules-load.d /etc/modprobe.d /etc/sysctl.d /etc/fstab /etc/network/interfaces /etc/udev/rules.d /etc/systemd/journald.conf.d /etc/apt/sources.list.d /etc/pve/datacenter.cfg /etc/pve/storage.cfg /etc/pve/nodes 2>/dev/null`
}

func BuildVMConfigCommand(vmType string, vmid int) (string, error) {
	if vmid <= 0 {
		return "", errors.New("无效的 VMID")
	}
	if vmType == "lxc" {
		return fmt.Sprintf("pct config %d", vmid), nil
	}
	return fmt.Sprintf("qm config %d", vmid), nil
}

func BuildRestoreCommand(vmType string, vmid int, storage, archiveExt string, force bool) (string, error) {
	if vmid <= 0 {
		return "", errors.New("无效的 VMID")
	}
	storage = strings.TrimSpace(storage)
	if !validStorageName.MatchString(storage) {
		return "", fmt.Errorf("无效的目标存储名称: %s", storage)
	}
	forceFlag := ""
	if force {
		forceFlag = " --force 1"
	}
	if vmType == "lxc" {
		if archiveExt != ".tar.zst" && archiveExt != ".tar.gz" && archiveExt != ".tar.lzo" && archiveExt != ".tar" {
			return "", fmt.Errorf("不支持的 LXC 归档扩展名: %s", archiveExt)
		}
		tmpPath := fmt.Sprintf("/var/tmp/synopve-restore-%d%s", vmid, archiveExt)
		return fmt.Sprintf("set -e; trap 'rm -f %s' EXIT; cat > %s; pct restore %d %s --storage %s%s", tmpPath, tmpPath, vmid, tmpPath, storage, forceFlag), nil
	}
	switch archiveExt {
	case ".vma.zst":
		return fmt.Sprintf("set -o pipefail; zstd -d -c | qmrestore - %d --storage %s%s", vmid, storage, forceFlag), nil
	case ".vma.gz":
		return fmt.Sprintf("set -o pipefail; gzip -d -c | qmrestore - %d --storage %s%s", vmid, storage, forceFlag), nil
	case ".vma.lzo":
		return fmt.Sprintf("set -o pipefail; lzop -d -c | qmrestore - %d --storage %s%s", vmid, storage, forceFlag), nil
	case ".vma":
		return fmt.Sprintf("qmrestore - %d --storage %s%s", vmid, storage, forceFlag), nil
	default:
		return "", fmt.Errorf("不支持的 QEMU 归档扩展名: %s", archiveExt)
	}
}

func (km *KeyManager) StreamCommandToWriter(ctx context.Context, node config.Node, remoteCmd string, dst io.Writer, onLog func(line string)) error {
	cmd := exec.CommandContext(ctx, "ssh", km.SSHArgs(node, remoteCmd)...)
	cmd.Stdout = dst
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			if onLog != nil {
				onLog(sc.Text())
			}
		}
	}()
	waitErr := cmd.Wait()
	<-logDone
	return waitErr
}

func (km *KeyManager) StreamReaderToCommand(ctx context.Context, node config.Node, remoteCmd string, src io.Reader, onLog func(line string)) error {
	cmd := exec.CommandContext(ctx, "ssh", km.SSHArgs(node, remoteCmd)...)
	cmd.Stdin = src
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var wg = make(chan struct{}, 2)
	scanPipe := func(r io.Reader) {
		defer func() { wg <- struct{}{} }()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			if onLog != nil {
				onLog(sc.Text())
			}
		}
	}
	go scanPipe(stdoutPipe)
	go scanPipe(stderrPipe)
	waitErr := cmd.Wait()
	<-wg
	<-wg
	return waitErr
}
