package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type RawPort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

type RawHostConfig struct {
	NetworkMode string `json:"NetworkMode"`
}

type RawContainer struct {
	ID         string            `json:"Id"`
	Names      []string          `json:"Names"`
	Image      string            `json:"Image"`
	ImageID    string            `json:"ImageID"`
	Created    int64             `json:"Created"`
	State      string            `json:"State"`
	Status     string            `json:"Status"`
	Ports      []RawPort         `json:"Ports"`
	Labels     map[string]string `json:"Labels"`
	HostConfig RawHostConfig     `json:"HostConfig"`
}

type PortMapping struct {
	PublicPort  int    `json:"public_port"`
	PrivatePort int    `json:"private_port"`
	Type        string `json:"type"`
	IP          string `json:"ip,omitempty"`
}

type DiscoveredApp struct {
	Key            string        `json:"key"`
	ContainerID    string        `json:"container_id"`
	ContainerName  string        `json:"container_name"`
	Name           string        `json:"name"`
	Image          string        `json:"image"`
	State          string        `json:"state"`
	Status         string        `json:"status"`
	NetworkMode    string        `json:"network_mode"`
	ComposeProject string        `json:"compose_project,omitempty"`
	Category       string        `json:"category"`
	Icon           string        `json:"icon"`
	Description    string        `json:"description,omitempty"`
	DefaultURL     string        `json:"default_url,omitempty"`
	Protocol       string        `json:"protocol"`
	PrimaryPort    int           `json:"primary_port"`
	Path           string        `json:"path,omitempty"`
	Ports          []PortMapping `json:"ports"`
	IsWebApp       bool          `json:"is_web_app"`
	IsInfra        bool          `json:"is_infra"`
	LabelHidden    bool          `json:"label_hidden"`
	Created        int64         `json:"created"`
}

type EngineStatus struct {
	Connected     bool   `json:"connected"`
	Endpoint      string `json:"endpoint"`
	DockerVersion string `json:"docker_version,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
}

type Client struct {
	endpoint   string
	baseURL    string
	httpClient *http.Client
	socketPath string
}

func NewClient(endpoint string) *Client {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		ep = "unix:///var/run/docker.sock"
	}

	var socketPath string
	baseURL := "http://docker"

	if strings.HasPrefix(ep, "unix://") {
		socketPath = strings.TrimPrefix(ep, "unix://")
	} else if strings.HasPrefix(ep, "/") {
		socketPath = ep
		ep = "unix://" + ep
	} else if strings.HasPrefix(ep, "tcp://") {
		baseURL = "http://" + strings.TrimPrefix(ep, "tcp://")
	} else if strings.HasPrefix(ep, "http://") || strings.HasPrefix(ep, "https://") {
		baseURL = strings.TrimRight(ep, "/")
	} else {
		baseURL = "http://" + strings.TrimRight(ep, "/")
	}

	transport := &http.Transport{
		DisableKeepAlives: true,
	}
	if socketPath != "" {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		}
	}

	return &Client{
		endpoint:   ep,
		baseURL:    baseURL,
		socketPath: socketPath,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   8 * time.Second,
		},
	}
}

func (c *Client) CheckStatus(ctx context.Context) EngineStatus {
	st := EngineStatus{
		Endpoint: c.endpoint,
	}
	if c.socketPath != "" {
		if _, err := os.Stat(c.socketPath); err != nil {
			st.ErrorCode, st.ErrorMessage = classifyError(err)
			return st
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/version", nil)
	if err != nil {
		st.ErrorCode = "invalid_endpoint"
		st.ErrorMessage = err.Error()
		return st
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		st.ErrorCode, st.ErrorMessage = classifyError(err)
		return st
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		st.ErrorCode = "http_error"
		st.ErrorMessage = fmt.Sprintf("Docker API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		return st
	}

	var ver struct {
		Version string `json:"Version"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ver)
	st.Connected = true
	st.DockerVersion = ver.Version
	return st
}

func (c *Client) ListContainers(ctx context.Context) ([]DiscoveredApp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("docker API status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var raw []RawContainer
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode containers: %w", err)
	}

	apps := make([]DiscoveredApp, 0, len(raw))
	for _, rc := range raw {
		apps = append(apps, buildDiscoveredApp(rc))
	}

	sort.Slice(apps, func(i, j int) bool {
		if (apps[i].State == "running") != (apps[j].State == "running") {
			return apps[i].State == "running"
		}
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	return apps, nil
}

// InspectContainerAPIKey inspects a container's Env (API_KEY / SUBS_CHECK_API_KEY)
// and, if absent, checks readable /app/config/config.yaml bind mounts for `api-key:`.
func (c *Client) InspectContainerAPIKey(ctx context.Context, containerIDOrName string) string {
	if strings.TrimSpace(containerIDOrName) == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/containers/"+url.PathEscape(containerIDOrName)+"/json", nil)
	if err != nil {
		return ""
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}

	var detail struct {
		Config struct {
			Env []string `json:"Env"`
		} `json:"Config"`
		Mounts []struct {
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		} `json:"Mounts"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&detail); err != nil {
		return ""
	}

	for _, env := range detail.Config.Env {
		for _, prefix := range []string{"API_KEY=", "SUBS_CHECK_API_KEY="} {
			if strings.HasPrefix(env, prefix) {
				if v := strings.TrimSpace(strings.TrimPrefix(env, prefix)); v != "" {
					return v
				}
			}
		}
	}

	for _, m := range detail.Mounts {
		dst := strings.TrimRight(m.Destination, "/")
		if dst == "/app/config" || strings.HasSuffix(dst, "/config") {
			if k := readYAMLAPIKey(filepath.Join(m.Source, "config.yaml")); k != "" {
				return k
			}
		}
	}
	return ""
}

func readYAMLAPIKey(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "api-key:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "api-key:"))
			if idx := strings.Index(val, " #"); idx >= 0 {
				val = strings.TrimSpace(val[:idx])
			}
			val = strings.Trim(val, `"'`)
			if val != "" {
				return val
			}
		}
	}
	return ""
}

func buildDiscoveredApp(rc RawContainer) DiscoveredApp {
	cname := ""
	if len(rc.Names) > 0 {
		cname = strings.TrimPrefix(rc.Names[0], "/")
	}
	if cname == "" && len(rc.ID) >= 12 {
		cname = rc.ID[:12]
	}

	labels := rc.Labels
	if labels == nil {
		labels = map[string]string{}
	}

	profile, matched := MatchApp(rc.Image, cname)

	displayName := firstNonEmpty(
		labels["syno.portal.name"],
		labels["homepage.name"],
		labels["org.opencontainers.image.title"],
	)
	if displayName == "" {
		if matched {
			displayName = appendEnvSuffix(profile.Name, cname)
		} else {
			displayName = prettifyName(cname)
		}
	}

	category := firstNonEmpty(
		labels["syno.portal.category"],
		labels["homepage.group"],
	)
	if category == "" {
		if matched {
			category = profile.Category
		} else {
			category = "其他应用"
		}
	}

	icon := firstNonEmpty(
		labels["syno.portal.icon"],
		labels["homepage.icon"],
	)
	if icon == "" && matched {
		icon = profile.Icon
	}

	desc := firstNonEmpty(
		labels["syno.portal.description"],
		labels["homepage.description"],
		labels["org.opencontainers.image.description"],
	)

	explicitURL := firstNonEmpty(
		labels["syno.portal.url"],
		labels["homepage.href"],
	)

	ports := dedupeAndSortPorts(rc.Ports, profile.DefaultPort)

	primaryPort := 0
	if pStr := labels["syno.portal.port"]; pStr != "" {
		if p, err := strconv.Atoi(strings.TrimSpace(pStr)); err == nil && p > 0 {
			primaryPort = p
		}
	}
	if primaryPort == 0 && len(ports) > 0 {
		primaryPort = ports[0].PublicPort
	}
	// Host network mode: Docker doesn't populate PublicPort, so fall back to known app default port
	if primaryPort == 0 && rc.HostConfig.NetworkMode == "host" && matched && profile.DefaultPort > 0 && !profile.IsInfra {
		primaryPort = profile.DefaultPort
	}

	protocol := strings.ToLower(strings.TrimSpace(labels["syno.portal.protocol"]))
	if protocol != "http" && protocol != "https" {
		if matched && profile.Protocol != "" {
			protocol = profile.Protocol
		} else if isLikelyHTTPSPort(primaryPort) {
			protocol = "https"
		} else {
			protocol = "http"
		}
	}

	path := strings.TrimSpace(labels["syno.portal.path"])
	if path == "" && matched && profile.DefaultPath != "" {
		path = profile.DefaultPath
	}
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	isInfra := matched && profile.IsInfra
	isWebApp := explicitURL != "" || (primaryPort > 0 && !isInfra)

	labelHidden := strings.EqualFold(labels["syno.portal.hidden"], "true") ||
		labels["syno.portal.hidden"] == "1"

	shortID := rc.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}

	return DiscoveredApp{
		Key:            cname,
		ContainerID:    shortID,
		ContainerName:  cname,
		Name:           displayName,
		Image:          rc.Image,
		State:          rc.State,
		Status:         rc.Status,
		NetworkMode:    rc.HostConfig.NetworkMode,
		ComposeProject: labels["com.docker.compose.project"],
		Category:       category,
		Icon:           icon,
		Description:    desc,
		DefaultURL:     explicitURL,
		Protocol:       protocol,
		PrimaryPort:    primaryPort,
		Path:           path,
		Ports:          ports,
		IsWebApp:       isWebApp,
		IsInfra:        isInfra,
		LabelHidden:    labelHidden,
		Created:        rc.Created,
	}
}

func dedupeAndSortPorts(raw []RawPort, preferredPrivate int) []PortMapping {
	seen := map[string]PortMapping{}
	for _, p := range raw {
		if p.PublicPort <= 0 {
			continue
		}
		typ := strings.ToLower(p.Type)
		if typ == "" {
			typ = "tcp"
		}
		key := fmt.Sprintf("%d/%s", p.PublicPort, typ)
		if existing, ok := seen[key]; ok {
			// Prefer IPv4 binding entry when deduplicating 0.0.0.0 vs ::
			if existing.IP == "::" && p.IP != "::" {
				seen[key] = PortMapping{
					PublicPort:  p.PublicPort,
					PrivatePort: p.PrivatePort,
					Type:        typ,
					IP:          p.IP,
				}
			}
			continue
		}
		seen[key] = PortMapping{
			PublicPort:  p.PublicPort,
			PrivatePort: p.PrivatePort,
			Type:        typ,
			IP:          p.IP,
		}
	}

	out := make([]PortMapping, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		si := portScore(out[i], preferredPrivate)
		sj := portScore(out[j], preferredPrivate)
		if si != sj {
			return si > sj
		}
		return out[i].PublicPort < out[j].PublicPort
	})
	return out
}

func portScore(p PortMapping, preferredPrivate int) int {
	score := 0
	if p.Type == "tcp" {
		score += 100
	}
	if preferredPrivate > 0 && p.PrivatePort == preferredPrivate {
		score += 80
	}
	switch p.PrivatePort {
	case 80, 443, 8080, 3000, 8000, 5000, 8096, 8123, 9000, 8443, 9443:
		score += 40
	}
	switch p.PublicPort {
	case 80, 443, 8080, 3000, 8000, 5000, 8096, 8123, 9000, 8443, 9443:
		score += 20
	}
	// Penalize common non-HTTP database/RPC ports
	switch p.PrivatePort {
	case 5432, 3306, 6379, 27017, 53, 22, 6881:
		score -= 60
	}
	return score
}

func isLikelyHTTPSPort(port int) bool {
	switch port {
	case 443, 8443, 9443, 5001:
		return true
	default:
		return false
	}
}

func appendEnvSuffix(baseName, containerName string) string {
	lower := strings.ToLower(containerName)
	for _, env := range []struct {
		suffix string
		label  string
	}{
		{"-dev", "Dev"},
		{"_dev", "Dev"},
		{"-test", "Test"},
		{"_test", "Test"},
		{"-staging", "Staging"},
		{"-beta", "Beta"},
	} {
		if strings.HasSuffix(lower, env.suffix) && !strings.Contains(strings.ToLower(baseName), strings.ToLower(env.label)) {
			return baseName + " (" + env.label + ")"
		}
	}
	return baseName
}

func prettifyName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "_", " ")
	s = strings.ReplaceAll(s, "-", " ")
	parts := strings.Fields(s)
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return raw
	}
	return strings.Join(parts, " ")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func classifyError(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || strings.Contains(strings.ToLower(err.Error()), "permission denied") {
		return "permission_denied", "无权访问 Docker Socket（/var/run/docker.sock）。请在群晖 SSH 或任务计划中以 root 运行授权脚本，或改用 Docker TCP/代理地址。"
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || strings.Contains(strings.ToLower(err.Error()), "no such file") {
		return "not_found", "未找到 Docker Socket（/var/run/docker.sock）。请确认群晖已安装并启动 Container Manager（Docker）套件。"
	}
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "connection refused") {
		return "connection_refused", "无法连接到 Docker 服务，请确认 Container Manager 正在运行或检查自定义 Docker 接口地址。"
	}
	return "docker_error", err.Error()
}
