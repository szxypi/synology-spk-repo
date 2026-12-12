//go:build !linux

package peercred

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"syno-root-auth/internal/protocol"
)

// FromConn provides a non-Linux fallback (for macOS unit tests).
func FromConn(conn net.Conn, packagesRoot string) (protocol.CallerIdentity, error) {
	if _, ok := conn.(*net.UnixConn); !ok {
		return protocol.CallerIdentity{}, fmt.Errorf("not a unix socket connection")
	}
	uid := uint32(os.Getuid())
	gid := uint32(os.Getgid())
	uname := fmt.Sprintf("uid:%d", uid)
	if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil {
		uname = u.Username
	}
	exe, _ := os.Executable()
	return protocol.CallerIdentity{
		PID:         os.Getpid(),
		UID:         uid,
		GID:         gid,
		Username:    uname,
		ExePath:     exe,
		PackageName: ResolvePackageName(uname, exe, packagesRoot),
	}, nil
}

func ResolvePackageName(username, exePath, packagesRoot string) string {
	if packagesRoot == "" {
		packagesRoot = "/var/packages"
	}
	if username != "" && username != "root" && !strings.HasPrefix(username, "uid:") {
		if fi, err := os.Stat(filepath.Join(packagesRoot, username)); err == nil && fi.IsDir() {
			return username
		}
	}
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
