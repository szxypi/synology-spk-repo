package easytier

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// SystemStatus reports DSM / Linux host environment and TUN readiness.
type SystemStatus struct {
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	Hostname       string `json:"hostname"`
	Kernel         string `json:"kernel"`
	DSMVersion     string `json:"dsm_version,omitempty"`
	UID            int    `json:"uid"`
	TunDeviceExist bool   `json:"tun_device_exist"`
	TunWritable    bool   `json:"tun_writable"`
	TunModuleExist bool   `json:"tun_module_exist"`
	CoreHasNetCap  bool   `json:"core_has_net_cap"`
	TunReady       bool   `json:"tun_ready"`
	CoreBinary     string `json:"core_binary"`
	CLIBinary      string `json:"cli_binary"`
	CoreVersion    string `json:"core_version"`
	CLIVersion     string `json:"cli_version"`
}

// ProcUsage represents live OS resource usage for a running easytier-core PID.
type ProcUsage struct {
	RSSBytes uint64 `json:"rss_bytes"`
	Threads  int    `json:"threads"`
}

// ReadProcUsage reads RSS memory and thread count from /proc/<pid>/status on Linux.
func ReadProcUsage(pid int) ProcUsage {
	if pid <= 0 || runtime.GOOS != "linux" {
		return ProcUsage{}
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return ProcUsage{}
	}
	var out ProcUsage
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
					out.RSSBytes = kb * 1024
				}
			}
		} else if strings.HasPrefix(line, "Threads:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if t, err := strconv.Atoi(fields[1]); err == nil {
					out.Threads = t
				}
			}
		}
	}
	return out
}

// InspectSystem checks host kernel, DSM version, /dev/net/tun, and binary capabilities.
func InspectSystem(coreBin, cliBin, coreVer, cliVer string) SystemStatus {
	host, _ := os.Hostname()
	st := SystemStatus{
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Hostname:    host,
		UID:         os.Getuid(),
		CoreBinary:  coreBin,
		CLIBinary:   cliBin,
		CoreVersion: coreVer,
		CLIVersion:  cliVer,
	}

	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		st.Kernel = strings.TrimSpace(string(b))
	}

	if b, err := os.ReadFile("/etc.defaults/VERSION"); err == nil {
		var prod, build string
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "productversion=") {
				prod = strings.Trim(strings.TrimPrefix(line, "productversion="), `"`)
			} else if strings.HasPrefix(line, "buildnumber=") {
				build = strings.Trim(strings.TrimPrefix(line, "buildnumber="), `"`)
			}
		}
		if prod != "" {
			if build != "" {
				st.DSMVersion = fmt.Sprintf("DSM %s-%s", prod, build)
			} else {
				st.DSMVersion = "DSM " + prod
			}
		}
	}

	if _, err := os.Stat("/dev/net/tun"); err == nil {
		st.TunDeviceExist = true
		if f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0); err == nil {
			_ = f.Close()
			st.TunWritable = true
		}
	}

	if _, err := os.Stat("/lib/modules/tun.ko"); err == nil {
		st.TunModuleExist = true
	}

	if st.UID == 0 {
		st.CoreHasNetCap = true
	} else if coreBin != "" {
		if out, err := exec.Command("getcap", coreBin).CombinedOutput(); err == nil {
			if strings.Contains(strings.ToLower(string(out)), "cap_net_admin") {
				st.CoreHasNetCap = true
			}
		}
	}

	st.TunReady = st.TunDeviceExist && st.TunWritable && st.CoreHasNetCap
	return st
}
