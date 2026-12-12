//go:build linux

package peercred

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"syno-root-auth/internal/protocol"
)

// FromConn extracts kernel-verified PID/UID/GID from a Unix domain socket connection.
func FromConn(conn net.Conn, packagesRoot string) (protocol.CallerIdentity, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return protocol.CallerIdentity{}, fmt.Errorf("not a unix socket connection")
	}
	rawConn, err := uc.SyscallConn()
	if err != nil {
		return protocol.CallerIdentity{}, fmt.Errorf("syscall conn: %w", err)
	}
	var cred *syscall.Ucred
	var sockErr error
	if err := rawConn.Control(func(fd uintptr) {
		cred, sockErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return protocol.CallerIdentity{}, fmt.Errorf("raw control: %w", err)
	}
	if sockErr != nil {
		return protocol.CallerIdentity{}, fmt.Errorf("SO_PEERCRED failed: %w", sockErr)
	}
	return EnrichIdentity(int(cred.Pid), cred.Uid, cred.Gid, packagesRoot), nil
}

// EnrichIdentity resolves username, exe path, cmdline, and DSM package name.
func EnrichIdentity(pid int, uid, gid uint32, packagesRoot string) protocol.CallerIdentity {
	id := protocol.CallerIdentity{
		PID: pid,
		UID: uid,
		GID: gid,
	}
	if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil {
		id.Username = u.Username
	} else {
		id.Username = fmt.Sprintf("uid:%d", uid)
	}
	if pid > 0 {
		if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
			id.ExePath = strings.TrimSuffix(exe, " (deleted)")
		}
		if rawCmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil && len(rawCmd) > 0 {
			parts := bytes.Split(bytes.TrimRight(rawCmd, "\x00"), []byte{0})
			strs := make([]string, 0, len(parts))
			for _, p := range parts {
				if len(p) > 0 {
					strs = append(strs, string(p))
				}
			}
			id.Cmdline = strings.Join(strs, " ")
		}
	}
	id.PackageName = ResolvePackageName(id.Username, id.ExePath, packagesRoot)
	return id
}

// ResolvePackageName maps a caller's username or executable path to an installed DSM package.
func ResolvePackageName(username, exePath, packagesRoot string) string {
	if packagesRoot == "" {
		packagesRoot = "/var/packages"
	}
	// 1. Direct match: DSM 7 runs packages as a dedicated user named after the package (or conf/privilege username).
	if username != "" && username != "root" && !strings.HasPrefix(username, "uid:") {
		if fi, err := os.Stat(filepath.Join(packagesRoot, username)); err == nil && fi.IsDir() {
			return username
		}
	}
	// 2. Match executable path under /var/packages/<Pkg>/... or /volumeX/@appstore/<Pkg>/...
	if exePath != "" {
		clean := filepath.Clean(exePath)
		parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
		if len(parts) >= 3 && parts[0] == "var" && parts[1] == "packages" {
			return parts[2]
		}
		if len(parts) >= 3 && strings.HasPrefix(parts[0], "volume") && parts[1] == "@appstore" {
			return parts[2]
		}
	}
	if username != "" {
		return "user:" + username
	}
	return "unknown"
}
