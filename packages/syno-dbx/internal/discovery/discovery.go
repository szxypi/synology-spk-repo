package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type LocalDBService struct {
	Name   string `json:"name"`
	DBType string `json:"db_type"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Note   string `json:"note"`
}

type DockerDBContainer struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	Image         string `json:"image"`
	DBType        string `json:"db_type"`
	State         string `json:"state"`
	NetworkMode   string `json:"network_mode,omitempty"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	PrivatePort   int    `json:"private_port"`
}

type DockerStatus struct {
	Connected    bool   `json:"connected"`
	Endpoint     string `json:"endpoint"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type StorageStats struct {
	DataDir         string `json:"data_dir"`
	DBSizeBytes     int64  `json:"db_size_bytes"`
	BackupRoot      string `json:"backup_root"`
	BackupCount     int    `json:"backup_count"`
	BackupBytes     int64  `json:"backup_bytes"`
	PluginCount     int    `json:"plugin_count"`
	JDBCInstalled   bool   `json:"jdbc_installed"`
	TotalBytes      int64  `json:"total_bytes"`
	JavaDetected    string `json:"java_detected,omitempty"`
}

type BackupFile struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

type PathCheckResult struct {
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	IsDir    bool   `json:"is_dir"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	Hint     string `json:"hint"`
}

type Snapshot struct {
	HostIPs          []string            `json:"host_ips"`
	LocalServices    []LocalDBService    `json:"local_services"`
	Docker           DockerStatus        `json:"docker"`
	DockerContainers []DockerDBContainer `json:"docker_containers"`
	Storage          StorageStats        `json:"storage"`
}

type knownPort struct {
	Port   int
	Name   string
	DBType string
	Note   string
}

var defaultLocalPorts = []knownPort{
	{Port: 3306, Name: "MySQL / MariaDB", DBType: "mysql", Note: "群晖 MariaDB 10 / 本地 MySQL"},
	{Port: 3307, Name: "MariaDB 备用端口", DBType: "mysql", Note: "群晖 MariaDB 多实例端口"},
	{Port: 5432, Name: "PostgreSQL", DBType: "postgres", Note: "本地 PostgreSQL 实例"},
	{Port: 6379, Name: "Redis", DBType: "redis", Note: "本地 Redis 缓存服务"},
	{Port: 27017, Name: "MongoDB", DBType: "mongodb", Note: "本地 MongoDB 文档库"},
	{Port: 8123, Name: "ClickHouse HTTP", DBType: "clickhouse", Note: "ClickHouse HTTP 接口"},
	{Port: 9000, Name: "ClickHouse Native", DBType: "clickhouse", Note: "ClickHouse TCP 协议"},
	{Port: 1433, Name: "SQL Server", DBType: "sqlserver", Note: "Microsoft SQL Server"},
	{Port: 9200, Name: "Elasticsearch", DBType: "elasticsearch", Note: "Elasticsearch HTTP API"},
	{Port: 5236, Name: "达梦数据库 (DM8)", DBType: "dameng", Note: "国产达梦数据库"},
	{Port: 54321, Name: "人大金仓 (KingbaseES)", DBType: "kingbase", Note: "国产人大金仓数据库"},
	{Port: 15672, Name: "RabbitMQ 管理/MQ", DBType: "rabbitmq", Note: "RabbitMQ 控制台端口"},
	{Port: 9092, Name: "Kafka", DBType: "kafka", Note: "Apache Kafka Broker"},
	{Port: 8848, Name: "Nacos", DBType: "nacos", Note: "Nacos 配置与注册中心"},
}

// Inspect collects NAS host IPs, local database port probes, optional Docker DB containers, and storage/Java diagnostics.
func Inspect(ctx context.Context, dbxDataDir, backupRoot, dockerEndpoint, configuredJava string) Snapshot {
	snap := Snapshot{
		HostIPs:          DetectHostIPs(),
		LocalServices:    probeLocalPorts(ctx),
		DockerContainers: []DockerDBContainer{},
		Storage:          inspectStorage(dbxDataDir, backupRoot, configuredJava),
	}
	snap.Docker, snap.DockerContainers = probeDocker(ctx, dockerEndpoint)
	return snap
}

func DetectHostIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	seen := map[string]bool{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(iface.Name, "docker") || strings.HasPrefix(iface.Name, "veth") || strings.HasPrefix(iface.Name, "br-") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				s := ip4.String()
				if !seen[s] {
					seen[s] = true
					ips = append(ips, s)
				}
			}
		}
	}
	sort.Strings(ips)
	return ips
}

func probeLocalPorts(ctx context.Context) []LocalDBService {
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out = make([]LocalDBService, 0)
	)

	for _, kp := range defaultLocalPorts {
		wg.Add(1)
		go func(item knownPort) {
			defer wg.Done()
			d := net.Dialer{Timeout: 250 * time.Millisecond}
			conn, err := d.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", item.Port))
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			out = append(out, LocalDBService{
				Name:   item.Name,
				DBType: item.DBType,
				Host:   "127.0.0.1",
				Port:   item.Port,
				Note:   item.Note,
			})
			mu.Unlock()
		}(kp)
	}
	wg.Wait()

	sort.Slice(out, func(i, j int) bool {
		return out[i].Port < out[j].Port
	})
	return out
}

type rawPort struct {
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

type rawHostConfig struct {
	NetworkMode string `json:"NetworkMode"`
}

type rawContainer struct {
	ID         string        `json:"Id"`
	Names      []string      `json:"Names"`
	Image      string        `json:"Image"`
	State      string        `json:"State"`
	Ports      []rawPort     `json:"Ports"`
	HostConfig rawHostConfig `json:"HostConfig"`
}

func probeDocker(ctx context.Context, endpoint string) (DockerStatus, []DockerDBContainer) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		ep = "unix:///var/run/docker.sock"
	}
	status := DockerStatus{Endpoint: ep}

	var socketPath string
	baseURL := "http://docker"
	switch {
	case strings.HasPrefix(ep, "unix://"):
		socketPath = strings.TrimPrefix(ep, "unix://")
	case strings.HasPrefix(ep, "/"):
		socketPath = ep
	case strings.HasPrefix(ep, "tcp://"):
		baseURL = "http://" + strings.TrimPrefix(ep, "tcp://")
	case strings.HasPrefix(ep, "http://") || strings.HasPrefix(ep, "https://"):
		baseURL = strings.TrimRight(ep, "/")
	default:
		baseURL = "http://" + strings.TrimRight(ep, "/")
	}

	transport := &http.Transport{DisableKeepAlives: true}
	if socketPath != "" {
		transport.DialContext = func(dctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(dctx, "unix", socketPath)
		}
	}

	client := &http.Client{Timeout: 2 * time.Second, Transport: transport}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/containers/json?all=1", nil)
	if err != nil {
		status.ErrorCode = "invalid_endpoint"
		status.ErrorMessage = err.Error()
		return status, []DockerDBContainer{}
	}

	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES):
			status.ErrorCode = "permission_denied"
			status.ErrorMessage = "无权访问 Docker Socket（可按页面指引执行 setup-docker-access.sh 授权）"
		case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT):
			status.ErrorCode = "socket_missing"
			status.ErrorMessage = "未检测到 Docker Socket（如未安装 Container Manager 可忽略）"
		default:
			status.ErrorCode = "connect_failed"
			status.ErrorMessage = err.Error()
		}
		return status, []DockerDBContainer{}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		status.ErrorCode = "http_error"
		status.ErrorMessage = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		return status, []DockerDBContainer{}
	}

	var raw []rawContainer
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		status.ErrorCode = "decode_error"
		status.ErrorMessage = err.Error()
		return status, []DockerDBContainer{}
	}

	status.Connected = true
	results := make([]DockerDBContainer, 0)
	for _, c := range raw {
		dbType, defaultPort, ok := classifyDBImage(c.Image)
		if !ok {
			continue
		}
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		port := pickContainerPort(c.Ports, defaultPort, c.HostConfig.NetworkMode)
		results = append(results, DockerDBContainer{
			ContainerID:   shortID(c.ID),
			ContainerName: name,
			Image:         c.Image,
			DBType:        dbType,
			State:         c.State,
			NetworkMode:   c.HostConfig.NetworkMode,
			Host:          "127.0.0.1",
			Port:          port,
			PrivatePort:   defaultPort,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].State != results[j].State {
			return results[i].State == "running"
		}
		return results[i].ContainerName < results[j].ContainerName
	})
	return status, results
}

func classifyDBImage(image string) (dbType string, defaultPort int, ok bool) {
	low := strings.ToLower(image)
	rules := []struct {
		match  string
		dbType string
		port   int
	}{
		{"mariadb", "mysql", 3306},
		{"mysql", "mysql", 3306},
		{"percona", "mysql", 3306},
		{"postgres", "postgres", 5432},
		{"pgvector", "postgres", 5432},
		{"timescale", "postgres", 5432},
		{"redis", "redis", 6379},
		{"valkey", "redis", 6379},
		{"mongo", "mongodb", 27017},
		{"clickhouse", "clickhouse", 8123},
		{"mssql", "sqlserver", 1433},
		{"sqlserver", "sqlserver", 1433},
		{"oracle", "oracle", 1521},
		{"elasticsearch", "elasticsearch", 9200},
		{"opensearch", "elasticsearch", 9200},
		{"dameng", "dameng", 5236},
		{"dm8", "dameng", 5236},
		{"kingbase", "kingbase", 54321},
		{"oceanbase", "oceanbase", 2881},
		{"tidb", "tidb", 4000},
		{"doris", "doris", 9030},
		{"starrocks", "starrocks", 9030},
		{"rabbitmq", "rabbitmq", 15672},
		{"kafka", "kafka", 9092},
		{"nacos", "nacos", 8848},
		{"tdengine", "tdengine", 6041},
		{"influxdb", "influxdb", 8086},
	}
	for _, r := range rules {
		if strings.Contains(low, r.match) {
			return r.dbType, r.port, true
		}
	}
	return "", 0, false
}

func pickContainerPort(ports []rawPort, preferredPrivate int, networkMode string) int {
	if strings.EqualFold(networkMode, "host") {
		return preferredPrivate
	}
	for _, p := range ports {
		if p.Type == "tcp" && p.PrivatePort == preferredPrivate && p.PublicPort > 0 {
			return p.PublicPort
		}
	}
	for _, p := range ports {
		if p.Type == "tcp" && p.PublicPort > 0 {
			return p.PublicPort
		}
	}
	return preferredPrivate
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func EffectiveBackupRoot(dbxDataDir, backupRoot string) string {
	if strings.TrimSpace(backupRoot) != "" {
		return filepath.Clean(backupRoot)
	}
	return filepath.Join(dbxDataDir, "backups")
}

func inspectStorage(dbxDataDir, backupRoot, configuredJava string) StorageStats {
	root := EffectiveBackupRoot(dbxDataDir, backupRoot)
	stats := StorageStats{
		DataDir:      dbxDataDir,
		BackupRoot:   root,
		JavaDetected: detectJava(configuredJava),
	}

	for _, fname := range []string{"dbx.db", "dbx.db-wal", "dbx.db-shm"} {
		if fi, err := os.Stat(filepath.Join(dbxDataDir, fname)); err == nil {
			stats.DBSizeBytes += fi.Size()
		}
	}

	_ = filepath.WalkDir(dbxDataDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			stats.TotalBytes += info.Size()
		}
		return nil
	})

	backups := ListBackups(root)
	stats.BackupCount = len(backups)
	for _, b := range backups {
		stats.BackupBytes += b.Size
	}

	for _, sub := range []string{"plugins", "agents"} {
		if entries, err := os.ReadDir(filepath.Join(dbxDataDir, sub)); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					stats.PluginCount++
					if strings.Contains(strings.ToLower(e.Name()), "jdbc") {
						stats.JDBCInstalled = true
					}
				}
			}
		}
	}
	return stats
}

func ListBackups(backupRoot string) []BackupFile {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		return []BackupFile{}
	}
	var out []BackupFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, BackupFile{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	return out
}

// ResolveBackupFile validates a single filename under backupRoot to prevent directory traversal.
func ResolveBackupFile(backupRoot, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", errors.New("非法备份文件名")
	}
	full := filepath.Join(backupRoot, name)
	absRoot, err := filepath.Abs(backupRoot)
	if err != nil {
		return "", err
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(absFull, absRoot+string(filepath.Separator)) {
		return "", errors.New("路径越界")
	}
	return absFull, nil
}

// CheckPathAccess verifies whether the SynoDBX process user can read/write a NAS path or shared folder.
func CheckPathAccess(rawPath string) PathCheckResult {
	p := filepath.Clean(strings.TrimSpace(rawPath))
	res := PathCheckResult{Path: p}
	if !filepath.IsAbs(p) {
		res.Hint = "请输入以 / 开头的绝对路径（例如 /volume1/backups/dbx）"
		return res
	}
	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			parent := filepath.Dir(p)
			if pInfo, pErr := os.Stat(parent); pErr == nil && pInfo.IsDir() {
				if f, wErr := os.CreateTemp(parent, ".syno-dbx-perm-*"); wErr == nil {
					_ = f.Close()
					_ = os.Remove(f.Name())
					res.Writable = true
					res.Readable = true
					res.Hint = "目录尚未创建，但父目录可写（启动时可自动创建）"
					return res
				}
			}
			res.Hint = "路径不存在或无权限访问上级目录；请在 DSM「控制面板 → 共享文件夹 → 权限 → 系统内部用户」为 SynoDBX 勾选读写权限"
			return res
		}
		res.Hint = fmt.Sprintf("无法访问路径: %v", err)
		return res
	}

	res.Exists = true
	res.IsDir = info.IsDir()
	if info.IsDir() {
		if _, rErr := os.ReadDir(p); rErr == nil {
			res.Readable = true
		}
		if f, wErr := os.CreateTemp(p, ".syno-dbx-perm-*"); wErr == nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			res.Writable = true
		}
	} else {
		if f, rErr := os.Open(p); rErr == nil {
			_ = f.Close()
			res.Readable = true
		}
		if f, wErr := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0); wErr == nil {
			_ = f.Close()
			res.Writable = true
		}
	}

	if res.Readable && res.Writable {
		res.Hint = "权限正常：SynoDBX 具备读写权限"
	} else if res.Readable {
		res.Hint = "仅具备只读权限（若用于 SQLite 只读或文档浏览可正常使用；若用于备份目录请在 DSM 共享文件夹授予 SynoDBX 读写权限）"
	} else {
		res.Hint = "权限不足：请在 DSM「控制面板 → 共享文件夹 → 编辑 → 权限 → 系统内部用户」中为 SynoDBX 勾选读写权限"
	}
	return res
}

func detectJava(configured string) string {
	candidates := []string{}
	if strings.TrimSpace(configured) != "" {
		candidates = append(candidates, configured)
	}
	candidates = append(candidates,
		"/var/packages/Java17/target/j2sdk-image/bin/java",
		"/var/packages/Java8/target/j2sdk-image/jre/bin/java",
		"/usr/local/bin/java",
		"/usr/bin/java",
	)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("java"); err == nil {
		return p
	}
	return ""
}
