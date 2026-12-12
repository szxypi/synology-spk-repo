package executor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"syno-docker-updater/internal/config"
	"syno-docker-updater/internal/registry"
)

const (
	defaultDockerBin  = "/usr/local/bin/docker"
	defaultDockerSock = "/var/run/docker.sock"
	defaultSynoWebAPI = "/usr/syno/bin/synowebapi"
)

type DirectExecutor struct {
	DockerBin  string
	DockerSock string
	SynoWebAPI string
	hc         *http.Client
}

func NewDirectExecutor() *DirectExecutor {
	dockerBin := defaultDockerBin
	if _, err := os.Stat(dockerBin); err != nil {
		if p, err2 := exec.LookPath("docker"); err2 == nil {
			dockerBin = p
		}
	}
	sock := defaultDockerSock
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	return &DirectExecutor{
		DockerBin:  dockerBin,
		DockerSock: sock,
		SynoWebAPI: defaultSynoWebAPI,
		hc:         &http.Client{Transport: tr, Timeout: 15 * time.Minute},
	}
}

func (d *DirectExecutor) hasSynoWebAPI() bool {
	st, err := os.Stat(d.SynoWebAPI)
	return err == nil && !st.IsDir()
}

func (d *DirectExecutor) dockerAPI(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if err != nil {
		return nil, 0, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return raw, resp.StatusCode, err
}

func (d *DirectExecutor) Ping(ctx context.Context) EnvStatus {
	st := EnvStatus{
		Mode:                "direct_root",
		UID:                 os.Getuid(),
		SynoWebAPIAvailable: d.hasSynoWebAPI(),
	}
	raw, code, err := d.dockerAPI(ctx, http.MethodGet, "/version", nil, "")
	if err != nil {
		st.Error = fmt.Sprintf("连接 Docker 失败: %v", err)
		return st
	}
	if code >= 400 {
		st.Error = fmt.Sprintf("Docker API HTTP %d: %s", code, strings.TrimSpace(string(raw)))
		return st
	}
	var ver struct {
		Version string `json:"Version"`
	}
	if json.Unmarshal(raw, &ver) == nil {
		st.DockerVersion = ver.Version
	}
	if out, err := exec.CommandContext(ctx, d.DockerBin, "compose", "version", "--short").CombinedOutput(); err == nil {
		st.ComposeVersion = strings.TrimSpace(string(out))
	}
	return st
}

type dockerPSItem struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Created int64             `json:"Created"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

type dockerContainerInspect struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Image        string `json:"Image"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Restarting bool   `json:"Restarting"`
		ExitCode   int    `json:"ExitCode"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config          map[string]any `json:"Config"`
	HostConfig      map[string]any `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]map[string]any `json:"Networks"`
	} `json:"NetworkSettings"`
}

type dockerImageInspect struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
}

func (d *DirectExecutor) inspectImage(ctx context.Context, imageIDOrRef string) (*dockerImageInspect, error) {
	raw, code, err := d.dockerAPI(ctx, http.MethodGet, "/images/"+url.PathEscape(imageIDOrRef)+"/json", nil, "")
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("inspect image %s HTTP %d: %s", imageIDOrRef, code, strings.TrimSpace(string(raw)))
	}
	var info dockerImageInspect
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (d *DirectExecutor) inspectContainer(ctx context.Context, nameOrID string) (*dockerContainerInspect, error) {
	raw, code, err := d.dockerAPI(ctx, http.MethodGet, "/containers/"+url.PathEscape(nameOrID)+"/json", nil, "")
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("inspect container %s HTTP %d: %s", nameOrID, code, strings.TrimSpace(string(raw)))
	}
	var info dockerContainerInspect
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (d *DirectExecutor) Discover(ctx context.Context, composeDirs []string, includeStopped bool) (*Inventory, error) {
	env := d.Ping(ctx)
	if env.Error != "" {
		return nil, fmt.Errorf("%s", env.Error)
	}

	psPath := "/containers/json?all=1"
	if !includeStopped {
		psPath = "/containers/json"
	}
	raw, code, err := d.dockerAPI(ctx, http.MethodGet, psPath, nil, "")
	if err != nil {
		return nil, fmt.Errorf("列出容器失败: %w", err)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("列出容器 HTTP %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var list []dockerPSItem
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}

	// Cache image inspects to avoid redundant calls
	imgCache := map[string]*dockerImageInspect{}
	composeMap := map[string]*ComposeProjectInfo{}
	var standalone []ContainerInfo

	for _, item := range list {
		name := ""
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		if name == "" {
			name = item.ID[:12]
		}
		// Skip our own rollback temporary containers if any exist mid-flight
		if strings.Contains(name, "-sdu-rollback-") {
			continue
		}

		imgInfo, ok := imgCache[item.ImageID]
		if !ok && item.ImageID != "" {
			if ii, err := d.inspectImage(ctx, item.ImageID); err == nil {
				imgInfo = ii
				imgCache[item.ImageID] = ii
			}
		}

		health := ""
		if strings.Contains(item.Status, "(healthy)") {
			health = "healthy"
		} else if strings.Contains(item.Status, "(unhealthy)") {
			health = "unhealthy"
		} else if strings.Contains(item.Status, "(health: starting)") {
			health = "starting"
		}

		var ports []string
		seenPort := map[string]bool{}
		for _, p := range item.Ports {
			var ps string
			if p.PublicPort > 0 {
				ps = fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			} else {
				ps = fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
			}
			if !seenPort[ps] {
				seenPort[ps] = true
				ports = append(ports, ps)
			}
		}

		ref := registry.ParseImageRef(item.Image)
		ci := ContainerInfo{
			ID:                 item.ID,
			ShortID:            shortID(item.ID),
			Name:               name,
			Image:              item.Image,
			ImageID:            item.ImageID,
			State:              item.State,
			StatusText:         item.Status,
			Health:             health,
			Created:            item.Created,
			ComposeProject:     item.Labels["com.docker.compose.project"],
			ComposeService:     item.Labels["com.docker.compose.service"],
			ComposeWorkDir:     item.Labels["com.docker.compose.project.working_dir"],
			ComposeConfigFiles: item.Labels["com.docker.compose.project.config_files"],
			Ports:              ports,
			Labels:             item.Labels,
			IsPinnedTag:        registry.IsPinnedTag(ref.Tag),
		}
		if imgInfo != nil {
			ci.RepoDigests = imgInfo.RepoDigests
		}

		if ci.ComposeProject != "" {
			proj, exists := composeMap[ci.ComposeProject]
			if !exists {
				var cfgFiles []string
				if ci.ComposeConfigFiles != "" {
					for _, f := range strings.Split(ci.ComposeConfigFiles, ",") {
						f = strings.TrimSpace(f)
						if f != "" {
							cfgFiles = append(cfgFiles, f)
						}
					}
				}
				proj = &ComposeProjectInfo{
					Key:         "compose:" + ci.ComposeProject,
					Name:        ci.ComposeProject,
					WorkingDir:  ci.ComposeWorkDir,
					ConfigFiles: cfgFiles,
					Containers:  []ContainerInfo{},
				}
				composeMap[ci.ComposeProject] = proj
			}
			proj.Containers = append(proj.Containers, ci)
			proj.TotalCount++
			if ci.State == "running" {
				proj.RunningCount++
			}
		} else {
			standalone = append(standalone, ci)
		}
	}

	// Merge disk-scanned compose directories
	diskProjects := scanComposeDirs(composeDirs)
	matchedWorkDirs := map[string]bool{}
	for _, p := range composeMap {
		if p.WorkingDir != "" {
			matchedWorkDirs[filepath.Clean(p.WorkingDir)] = true
		}
	}

	// Also associate standalone containers that actually match container_name in a disk compose file
	// only as metadata; keep Docker's actual compose label grouping authoritative while attaching disk info
	for _, dp := range diskProjects {
		cleanDir := filepath.Clean(dp.WorkingDir)
		if matchedWorkDirs[cleanDir] {
			// Attach disk services metadata to existing compose project
			for _, p := range composeMap {
				if filepath.Clean(p.WorkingDir) == cleanDir {
					p.DiskServices = dp.Services
					if len(p.ConfigFiles) == 0 {
						p.ConfigFiles = []string{dp.ConfigFile}
					}
					break
				}
			}
			continue
		}
		if existing, ok := composeMap[dp.Name]; ok {
			existing.DiskServices = dp.Services
			if existing.WorkingDir == "" {
				existing.WorkingDir = dp.WorkingDir
			}
			if len(existing.ConfigFiles) == 0 {
				existing.ConfigFiles = []string{dp.ConfigFile}
			}
			continue
		}
		// Stopped/uncreated compose project discovered on disk
		if includeStopped {
			composeMap[dp.Name] = &ComposeProjectInfo{
				Key:                "compose:" + dp.Name,
				Name:               dp.Name,
				WorkingDir:         dp.WorkingDir,
				ConfigFiles:        []string{dp.ConfigFile},
				Containers:         []ContainerInfo{},
				DiskServices:       dp.Services,
				TotalCount:         len(dp.Services),
				DiscoveredFromDisk: true,
			}
		}
	}

	projects := make([]ComposeProjectInfo, 0, len(composeMap))
	for _, p := range composeMap {
		sort.Slice(p.Containers, func(i, j int) bool { return p.Containers[i].Name < p.Containers[j].Name })
		projects = append(projects, *p)
	}
	sort.Slice(projects, func(i, j int) bool {
		// Running projects first, then alphabetical
		if (projects[i].RunningCount > 0) != (projects[j].RunningCount > 0) {
			return projects[i].RunningCount > 0
		}
		return projects[i].Name < projects[j].Name
	})
	sort.Slice(standalone, func(i, j int) bool {
		if (standalone[i].State == "running") != (standalone[j].State == "running") {
			return standalone[i].State == "running"
		}
		return standalone[i].Name < standalone[j].Name
	})

	return &Inventory{
		Env:                  env,
		ComposeProjects:      projects,
		StandaloneContainers: standalone,
	}, nil
}

func parseSynoSuccess(out []byte) bool {
	var resp struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &resp); err == nil {
		return resp.Success
	}
	return false
}

// SynoStopContainer stops a container via Synology's native synowebapi so Container Manager
// does NOT emit a false "容器意外停止" alert. Falls back to Docker stop if synowebapi is unavailable.
func (d *DirectExecutor) SynoStopContainer(ctx context.Context, containerName string, useSyno bool, logFn func(string)) (bool, error) {
	if useSyno && d.hasSynoWebAPI() {
		if logFn != nil {
			logFn(fmt.Sprintf("通过群晖 synowebapi 原生停止容器 %s（零误报模式）...", containerName))
		}
		cmd := exec.CommandContext(ctx, d.SynoWebAPI, "-s", "--exec",
			"api=SYNO.Docker.Container",
			"version=1",
			"method=stop",
			fmt.Sprintf("name=%q", containerName),
		)
		out, err := cmd.CombinedOutput()
		if err == nil && parseSynoSuccess(out) {
			// Wait until Docker reports container is no longer running
			d.waitUntilStopped(ctx, containerName, 25*time.Second)
			return true, nil
		}
		if logFn != nil {
			logFn(fmt.Sprintf("synowebapi stop 返回异常（回退到 docker stop）: err=%v out=%s", err, strings.TrimSpace(string(out))))
		}
	}

	if logFn != nil {
		logFn(fmt.Sprintf("执行 docker stop %s...", containerName))
	}
	_, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerName)+"/stop?t=25", nil, "")
	if err != nil {
		return false, err
	}
	if code != http.StatusNoContent && code != http.StatusNotModified && code != http.StatusNotFound {
		return false, fmt.Errorf("docker stop %s HTTP %d", containerName, code)
	}
	return false, nil
}

func (d *DirectExecutor) waitUntilStopped(ctx context.Context, containerName string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ci, err := d.inspectContainer(ctx, containerName)
		if err != nil || !ci.State.Running {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (d *DirectExecutor) ContainerAction(ctx context.Context, containerName, action string, useSyno bool) error {
	switch action {
	case "stop":
		_, err := d.SynoStopContainer(ctx, containerName, useSyno, nil)
		return err
	case "start":
		if useSyno && d.hasSynoWebAPI() {
			cmd := exec.CommandContext(ctx, d.SynoWebAPI, "-s", "--exec",
				"api=SYNO.Docker.Container",
				"version=1",
				"method=start",
				fmt.Sprintf("name=%q", containerName),
			)
			if out, err := cmd.CombinedOutput(); err == nil && parseSynoSuccess(out) {
				return nil
			}
		}
		_, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerName)+"/start", nil, "")
		if err != nil {
			return err
		}
		if code >= 400 && code != http.StatusNotModified {
			return fmt.Errorf("docker start HTTP %d", code)
		}
		return nil
	case "restart":
		if useSyno && d.hasSynoWebAPI() {
			cmd := exec.CommandContext(ctx, d.SynoWebAPI, "-s", "--exec",
				"api=SYNO.Docker.Container",
				"version=1",
				"method=restart",
				fmt.Sprintf("name=%q", containerName),
			)
			if out, err := cmd.CombinedOutput(); err == nil && parseSynoSuccess(out) {
				return nil
			}
		}
		_, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerName)+"/restart?t=20", nil, "")
		if err != nil {
			return err
		}
		if code >= 400 {
			return fmt.Errorf("docker restart HTTP %d", code)
		}
		return nil
	default:
		return fmt.Errorf("不支持的操作: %s", action)
	}
}

func (d *DirectExecutor) ContainerLogs(ctx context.Context, containerName string, tail int) (string, error) {
	if tail <= 0 || tail > 1000 {
		tail = 120
	}
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&timestamps=1&tail=%d", url.PathEscape(containerName), tail)
	raw, code, err := d.dockerAPI(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("logs HTTP %d: %s", code, strings.TrimSpace(string(raw)))
	}
	return stripDockerLogFrames(raw), nil
}

func stripDockerLogFrames(raw []byte) string {
	// Docker non-TTY log stream uses 8-byte multiplexed headers: [stream,0,0,0,size(4)]
	if len(raw) < 8 || (raw[0] != 1 && raw[0] != 2) || raw[1] != 0 || raw[2] != 0 || raw[3] != 0 {
		return string(raw)
	}
	var out bytes.Buffer
	pos := 0
	for pos+8 <= len(raw) {
		if (raw[pos] != 1 && raw[pos] != 2) || raw[pos+1] != 0 || raw[pos+2] != 0 || raw[pos+3] != 0 {
			return string(raw)
		}
		sz := int(binary.BigEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if pos+sz > len(raw) {
			out.Write(raw[pos:])
			break
		}
		out.Write(raw[pos : pos+sz])
		pos += sz
	}
	return out.String()
}

func (d *DirectExecutor) PruneImages(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, d.DockerBin, "image", "prune", "-f")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("image prune 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (d *DirectExecutor) CheckTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error) {
	return d.runTarget(ctx, targetType, targetName, opts, false)
}

func (d *DirectExecutor) UpdateTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error) {
	return d.runTarget(ctx, targetType, targetName, opts, true)
}

func (d *DirectExecutor) runTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions, applyUpdate bool) (*UpdateResult, error) {
	inv, err := d.Discover(ctx, opts.ComposeDirs, true)
	if err != nil {
		return nil, err
	}
	res := &UpdateResult{
		Status: "up_to_date",
		Items:  []config.HistoryDetail{},
		Logs:   []string{},
	}
	logFn := func(msg string) {
		res.Logs = append(res.Logs, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg))
	}

	excluded := map[string]bool{}
	for _, s := range opts.ExcludedServices {
		excluded[strings.TrimSpace(s)] = true
	}

	regClient := registry.NewClient(opts.ProxyConfig)
	arch := runtime.GOARCH
	if arch == "" {
		arch = "amd64"
	}

	switch targetType {
	case "compose":
		var proj *ComposeProjectInfo
		for i := range inv.ComposeProjects {
			if inv.ComposeProjects[i].Name == targetName {
				proj = &inv.ComposeProjects[i]
				break
			}
		}
		if proj == nil {
			return nil, fmt.Errorf("未找到 Compose 项目: %s", targetName)
		}
		if len(proj.Containers) == 0 {
			res.Status = "skipped"
			res.Summary = fmt.Sprintf("Compose 项目 %s 当前无运行/已创建容器", targetName)
			logFn(res.Summary)
			return res, nil
		}
		diskSvcSet := map[string]bool{}
		for _, ds := range proj.DiskServices {
			if ds.ServiceName != "" {
				diskSvcSet[ds.ServiceName] = true
			}
		}
		logFn(fmt.Sprintf("开始%s Compose 项目 %s（目录: %s，共 %d 个容器）", actionLabel(applyUpdate), proj.Name, proj.WorkingDir, len(proj.Containers)))
		for _, c := range proj.Containers {
			svc := c.ComposeService
			if svc == "" {
				svc = c.Name
			}
			if len(diskSvcSet) > 0 && !diskSvcSet[svc] {
				logFn(fmt.Sprintf("跳过孤儿容器: %s（服务 %s 已不在当前 compose 配置中）", c.Name, svc))
				res.Items = append(res.Items, config.HistoryDetail{
					ContainerName: c.Name,
					ServiceName:   svc,
					Image:         c.Image,
					Status:        "skipped",
					Message:       "孤儿容器（已从 docker-compose.yml 移除，建议执行 compose up --remove-orphans 清理）",
				})
				continue
			}
			if excluded[svc] || excluded[c.Name] {
				logFn(fmt.Sprintf("跳过排除的服务: %s (%s)", svc, c.Image))
				res.Items = append(res.Items, config.HistoryDetail{
					ContainerName: c.Name,
					ServiceName:   svc,
					Image:         c.Image,
					Status:        "skipped",
					Message:       "已在项目配置中排除",
				})
				continue
			}
			detail, synoUsed, rolledBack := d.processComposeService(ctx, proj, c, opts, applyUpdate, regClient, arch, logFn)
			if synoUsed {
				res.SynoStopUsed = true
			}
			if rolledBack {
				res.RolledBack = true
			}
			res.Items = append(res.Items, detail)
		}

	case "container":
		var target *ContainerInfo
		for i := range inv.StandaloneContainers {
			if inv.StandaloneContainers[i].Name == targetName {
				target = &inv.StandaloneContainers[i]
				break
			}
		}
		// Fallback: also allow targeting a specific container even if inside compose
		if target == nil {
			for i := range inv.ComposeProjects {
				for j := range inv.ComposeProjects[i].Containers {
					if inv.ComposeProjects[i].Containers[j].Name == targetName {
						c := inv.ComposeProjects[i].Containers[j]
						target = &c
						break
					}
				}
			}
		}
		if target == nil {
			return nil, fmt.Errorf("未找到容器: %s", targetName)
		}
		logFn(fmt.Sprintf("开始%s独立容器 %s（镜像: %s）", actionLabel(applyUpdate), target.Name, target.Image))
		detail, synoUsed, rolledBack := d.processStandaloneContainer(ctx, *target, opts, applyUpdate, regClient, arch, logFn)
		if synoUsed {
			res.SynoStopUsed = true
		}
		if rolledBack {
			res.RolledBack = true
		}
		res.Items = append(res.Items, detail)

	default:
		return nil, fmt.Errorf("未知目标类型: %s", targetType)
	}

	summarizeResult(res, applyUpdate)
	return res, nil
}

func actionLabel(applyUpdate bool) string {
	if applyUpdate {
		return "更新"
	}
	return "检查"
}

func isDigestMatching(c ContainerInfo, remote *registry.RemoteDigestInfo) bool {
	if remote == nil {
		return false
	}
	if remote.ConfigDigest != "" && c.ImageID == remote.ConfigDigest {
		return true
	}
	for _, rd := range c.RepoDigests {
		if idx := strings.Index(rd, "@"); idx >= 0 {
			dg := rd[idx+1:]
			if dg == remote.IndexDigest || (remote.PlatformDigest != "" && dg == remote.PlatformDigest) {
				return true
			}
		}
	}
	return false
}

func (d *DirectExecutor) pullImage(ctx context.Context, imageRef string, opts UpdateOptions, regClient *registry.Client, arch string, logFn func(string)) (string, error) {
	ref := registry.ParseImageRef(imageRef)
	proxyURL := registry.MatchProxy(opts.ProxyConfig, ref.Registry)
	if proxyURL != "" {
		logFn(fmt.Sprintf("匹配代理规则 [%s -> %s]，通过内置 Registry V2 代理拉取 %s...", ref.Registry, proxyURL, imageRef))
		pr, pw := io.Pipe()
		errCh := make(chan error, 1)
		go func() {
			err := regClient.PullImageToDockerLoadTar(ctx, imageRef, proxyURL, "linux", arch, pw, logFn)
			_ = pw.CloseWithError(err)
			errCh <- err
		}()
		raw, code, loadErr := d.dockerAPI(ctx, http.MethodPost, "/images/load", pr, "application/x-tar")
		pullErr := <-errCh
		if pullErr != nil {
			return proxyURL, fmt.Errorf("代理拉取镜像失败: %w", pullErr)
		}
		if loadErr != nil {
			return proxyURL, fmt.Errorf("docker load 失败: %w", loadErr)
		}
		if code >= 400 {
			return proxyURL, fmt.Errorf("docker load HTTP %d: %s", code, strings.TrimSpace(string(raw)))
		}
		logFn(fmt.Sprintf("代理拉取并导入完成: %s", strings.TrimSpace(string(raw))))
		return proxyURL, nil
	}

	logFn(fmt.Sprintf("直连执行 docker pull %s...", imageRef))
	cmd := exec.CommandContext(ctx, d.DockerBin, "pull", imageRef)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker pull 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return "", nil
}

func (d *DirectExecutor) processComposeService(
	ctx context.Context,
	proj *ComposeProjectInfo,
	c ContainerInfo,
	opts UpdateOptions,
	applyUpdate bool,
	regClient *registry.Client,
	arch string,
	logFn func(string),
) (config.HistoryDetail, bool, bool) {
	svc := c.ComposeService
	if svc == "" {
		svc = c.Name
	}
	detail := config.HistoryDetail{
		ContainerName: c.Name,
		ServiceName:   svc,
		Image:         c.Image,
		OldImageID:    shortID(c.ImageID),
	}

	if opts.SkipPinnedTags && c.IsPinnedTag && !opts.ForcePull {
		detail.Status = "skipped"
		detail.Message = "已开启跳过固定版本号标签"
		logFn(fmt.Sprintf("[%s] 跳过固定版本镜像: %s", c.Name, c.Image))
		return detail, false, false
	}

	remote, err := regClient.GetRemoteDigest(ctx, c.Image, "linux", arch)
	if err != nil {
		logFn(fmt.Sprintf("[%s] 远程 Digest 检查失败: %v", c.Name, err))
		if !applyUpdate {
			detail.Status = "failed"
			detail.Message = fmt.Sprintf("检查失败: %v", err)
			return detail, false, false
		}
	} else {
		detail.RemoteDigest = shortID(remote.IndexDigest)
		detail.ProxyUsed = remote.ProxyUsed
		if isDigestMatching(c, remote) && !opts.ForcePull {
			detail.Status = "up_to_date"
			detail.Message = "已是最新镜像"
			logFn(fmt.Sprintf("[%s] 已是最新 (%s)", c.Name, shortID(remote.IndexDigest)))
			return detail, false, false
		}
		if !applyUpdate {
			detail.Status = "available"
			detail.Message = fmt.Sprintf("发现新版本 (%s)", shortID(remote.IndexDigest))
			logFn(fmt.Sprintf("[%s] 发现新版本: %s", c.Name, shortID(remote.IndexDigest)))
			return detail, false, false
		}
	}

	// Prepare rollback tag before pulling
	rollbackTag := ""
	if opts.AutoRollback && c.ImageID != "" {
		rollbackTag = fmt.Sprintf("sdu-rollback/%s:%d", sanitizeTag(c.Name), time.Now().Unix())
		if out, err := exec.CommandContext(ctx, d.DockerBin, "tag", c.ImageID, rollbackTag).CombinedOutput(); err != nil {
			logFn(fmt.Sprintf("[%s] 警告: 打回滚标签失败: %v (%s)", c.Name, err, strings.TrimSpace(string(out))))
			rollbackTag = ""
		}
	}
	defer func() {
		if rollbackTag != "" {
			_ = exec.CommandContext(context.Background(), d.DockerBin, "rmi", rollbackTag).Run()
		}
	}()

	proxyUsed, err := d.pullImage(ctx, c.Image, opts, regClient, arch, logFn)
	if proxyUsed != "" {
		detail.ProxyUsed = proxyUsed
	}
	if err != nil {
		detail.Status = "failed"
		detail.Message = err.Error()
		logFn(fmt.Sprintf("[%s] 拉取失败: %v", c.Name, err))
		return detail, false, false
	}

	newImg, err := d.inspectImage(ctx, c.Image)
	if err != nil {
		detail.Status = "failed"
		detail.Message = fmt.Sprintf("检查新镜像失败: %v", err)
		return detail, false, false
	}
	detail.NewImageID = shortID(newImg.ID)
	if newImg.ID == c.ImageID && !opts.ForcePull {
		detail.Status = "up_to_date"
		detail.Message = "拉取后镜像 ID 一致，无需重建"
		logFn(fmt.Sprintf("[%s] 镜像 ID 未变化 (%s)，无需重建", c.Name, shortID(newImg.ID)))
		return detail, false, false
	}

	synoUsed := false
	if c.State == "running" {
		used, stopErr := d.SynoStopContainer(ctx, c.Name, opts.UseSynoStop, logFn)
		synoUsed = used
		if stopErr != nil {
			logFn(fmt.Sprintf("[%s] 停止旧容器告警: %v", c.Name, stopErr))
		}
	}

	// Recreate via docker compose up -d --no-deps <service>
	args := []string{"compose"}
	for _, cf := range proj.ConfigFiles {
		args = append(args, "-f", cf)
	}
	args = append(args, "up", "-d", "--no-deps", svc)
	logFn(fmt.Sprintf("[%s] 执行 %s %s", c.Name, d.DockerBin, strings.Join(args, " ")))
	cmd := exec.CommandContext(ctx, d.DockerBin, args...)
	if proj.WorkingDir != "" {
		cmd.Dir = proj.WorkingDir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		logFn(fmt.Sprintf("[%s] compose up 失败: %v (%s)", c.Name, err, strings.TrimSpace(string(out))))
		if opts.AutoRollback && rollbackTag != "" {
			rbErr := d.rollbackComposeService(ctx, proj, svc, c.Name, c.Image, rollbackTag, opts.UseSynoStop, logFn)
			detail.Status = "rolled_back"
			if rbErr != nil {
				detail.Message = fmt.Sprintf("更新失败且回滚异常: %v", rbErr)
			} else {
				detail.Message = "启动失败，已自动回滚至旧镜像"
			}
			return detail, synoUsed, true
		}
		detail.Status = "failed"
		detail.Message = fmt.Sprintf("compose up 失败: %v", err)
		return detail, synoUsed, false
	}

	// Health check verification
	waitSec := opts.HealthWaitSeconds
	if waitSec <= 0 {
		waitSec = 45
	}
	if ok, reason := d.waitForContainerHealthy(ctx, c.Name, time.Duration(waitSec)*time.Second, logFn); !ok {
		logFn(fmt.Sprintf("[%s] 健康检查未通过: %s", c.Name, reason))
		if opts.AutoRollback && rollbackTag != "" {
			rbErr := d.rollbackComposeService(ctx, proj, svc, c.Name, c.Image, rollbackTag, opts.UseSynoStop, logFn)
			detail.Status = "rolled_back"
			if rbErr != nil {
				detail.Message = fmt.Sprintf("健康检查失败(%s)，回滚异常: %v", reason, rbErr)
			} else {
				detail.Message = fmt.Sprintf("健康检查失败(%s)，已自动回滚至旧镜像", reason)
			}
			return detail, synoUsed, true
		}
		detail.Status = "failed"
		detail.Message = "健康检查未通过: " + reason
		return detail, synoUsed, false
	}

	if opts.AutoPruneOldImage && c.ImageID != "" && c.ImageID != newImg.ID {
		_ = exec.CommandContext(ctx, d.DockerBin, "rmi", c.ImageID).Run()
		logFn(fmt.Sprintf("[%s] 已清理旧镜像 %s", c.Name, shortID(c.ImageID)))
	}

	detail.Status = "updated"
	detail.Message = fmt.Sprintf("已更新 %s -> %s", shortID(c.ImageID), shortID(newImg.ID))
	logFn(fmt.Sprintf("[%s] 更新成功并校验健康！", c.Name))
	return detail, synoUsed, false
}

func (d *DirectExecutor) rollbackComposeService(ctx context.Context, proj *ComposeProjectInfo, svc, containerName, imageRef, rollbackTag string, useSyno bool, logFn func(string)) error {
	logFn(fmt.Sprintf("[%s] 开始自动回滚至 %s...", containerName, rollbackTag))
	_, _ = d.SynoStopContainer(ctx, containerName, useSyno, logFn)
	if out, err := exec.CommandContext(ctx, d.DockerBin, "tag", rollbackTag, imageRef).CombinedOutput(); err != nil {
		return fmt.Errorf("恢复旧镜像标签失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	args := []string{"compose"}
	for _, cf := range proj.ConfigFiles {
		args = append(args, "-f", cf)
	}
	args = append(args, "up", "-d", "--no-deps", "--force-recreate", svc)
	cmd := exec.CommandContext(ctx, d.DockerBin, args...)
	if proj.WorkingDir != "" {
		cmd.Dir = proj.WorkingDir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("回滚 compose up 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	logFn(fmt.Sprintf("[%s] 已回滚并恢复旧版本容器运行", containerName))
	return nil
}

func (d *DirectExecutor) processStandaloneContainer(
	ctx context.Context,
	c ContainerInfo,
	opts UpdateOptions,
	applyUpdate bool,
	regClient *registry.Client,
	arch string,
	logFn func(string),
) (config.HistoryDetail, bool, bool) {
	detail := config.HistoryDetail{
		ContainerName: c.Name,
		Image:         c.Image,
		OldImageID:    shortID(c.ImageID),
	}

	if opts.SkipPinnedTags && c.IsPinnedTag && !opts.ForcePull {
		detail.Status = "skipped"
		detail.Message = "已开启跳过固定版本号标签"
		logFn(fmt.Sprintf("[%s] 跳过固定版本镜像: %s", c.Name, c.Image))
		return detail, false, false
	}

	remote, err := regClient.GetRemoteDigest(ctx, c.Image, "linux", arch)
	if err != nil {
		logFn(fmt.Sprintf("[%s] 远程 Digest 检查失败: %v", c.Name, err))
		if !applyUpdate {
			detail.Status = "failed"
			detail.Message = fmt.Sprintf("检查失败: %v", err)
			return detail, false, false
		}
	} else {
		detail.RemoteDigest = shortID(remote.IndexDigest)
		detail.ProxyUsed = remote.ProxyUsed
		if isDigestMatching(c, remote) && !opts.ForcePull {
			detail.Status = "up_to_date"
			detail.Message = "已是最新镜像"
			logFn(fmt.Sprintf("[%s] 已是最新 (%s)", c.Name, shortID(remote.IndexDigest)))
			return detail, false, false
		}
		if !applyUpdate {
			detail.Status = "available"
			detail.Message = fmt.Sprintf("发现新版本 (%s)", shortID(remote.IndexDigest))
			logFn(fmt.Sprintf("[%s] 发现新版本: %s", c.Name, shortID(remote.IndexDigest)))
			return detail, false, false
		}
	}

	oldInspect, err := d.inspectContainer(ctx, c.Name)
	if err != nil {
		detail.Status = "failed"
		detail.Message = fmt.Sprintf("读取容器配置失败: %v", err)
		return detail, false, false
	}

	proxyUsed, err := d.pullImage(ctx, c.Image, opts, regClient, arch, logFn)
	if proxyUsed != "" {
		detail.ProxyUsed = proxyUsed
	}
	if err != nil {
		detail.Status = "failed"
		detail.Message = err.Error()
		return detail, false, false
	}

	newImg, err := d.inspectImage(ctx, c.Image)
	if err != nil {
		detail.Status = "failed"
		detail.Message = fmt.Sprintf("检查新镜像失败: %v", err)
		return detail, false, false
	}
	detail.NewImageID = shortID(newImg.ID)
	if newImg.ID == c.ImageID && !opts.ForcePull {
		detail.Status = "up_to_date"
		detail.Message = "拉取后镜像 ID 一致，无需重建"
		return detail, false, false
	}

	wasRunning := oldInspect.State.Running
	synoUsed := false
	if wasRunning {
		used, stopErr := d.SynoStopContainer(ctx, c.Name, opts.UseSynoStop, logFn)
		synoUsed = used
		if stopErr != nil {
			detail.Status = "failed"
			detail.Message = fmt.Sprintf("停止旧容器失败: %v", stopErr)
			return detail, synoUsed, false
		}
	}

	// Rename old container for atomic lossless rollback
	backupName := fmt.Sprintf("%s-sdu-rollback-%d", c.Name, time.Now().Unix())
	if raw, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldInspect.ID)+"/rename?name="+url.QueryEscape(backupName), nil, ""); err != nil || code >= 400 {
		detail.Status = "failed"
		detail.Message = fmt.Sprintf("重命名旧容器失败: %v %s", err, strings.TrimSpace(string(raw)))
		if wasRunning {
			_ = d.ContainerAction(ctx, c.Name, "start", opts.UseSynoStop)
		}
		return detail, synoUsed, false
	}

	rollbackStandalone := func(newID string, reason string) (config.HistoryDetail, bool, bool) {
		logFn(fmt.Sprintf("[%s] 触发自动回滚 (%s)...", c.Name, reason))
		if newID != "" {
			_, _ = d.SynoStopContainer(ctx, c.Name, opts.UseSynoStop, logFn)
			_, _, _ = d.dockerAPI(ctx, http.MethodDelete, "/containers/"+url.PathEscape(newID)+"?force=1", nil, "")
		}
		_, _, _ = d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldInspect.ID)+"/rename?name="+url.QueryEscape(c.Name), nil, "")
		if wasRunning {
			_ = d.ContainerAction(ctx, c.Name, "start", opts.UseSynoStop)
		}
		detail.Status = "rolled_back"
		detail.Message = fmt.Sprintf("%s，已无损回滚至原容器", reason)
		logFn(fmt.Sprintf("[%s] 已无损回滚至原容器并恢复运行", c.Name))
		return detail, synoUsed, true
	}

	createBody, extraNets := buildCreatePayload(oldInspect, c.Image)
	payloadBytes, _ := json.Marshal(createBody)
	raw, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(c.Name), bytes.NewReader(payloadBytes), "application/json")
	if err != nil || code >= 400 {
		msg := fmt.Sprintf("创建新容器失败: %v %s", err, strings.TrimSpace(string(raw)))
		logFn(fmt.Sprintf("[%s] %s", c.Name, msg))
		if opts.AutoRollback {
			return rollbackStandalone("", msg)
		}
		detail.Status = "failed"
		detail.Message = msg
		return detail, synoUsed, false
	}
	var created struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(raw, &created)

	// Connect any additional networks
	for netName, epCfg := range extraNets {
		connPayload, _ := json.Marshal(map[string]any{
			"Container":      created.ID,
			"EndpointConfig": epCfg,
		})
		_, _, _ = d.dockerAPI(ctx, http.MethodPost, "/networks/"+url.PathEscape(netName)+"/connect", bytes.NewReader(connPayload), "application/json")
	}

	if wasRunning {
		if raw, code, err := d.dockerAPI(ctx, http.MethodPost, "/containers/"+url.PathEscape(created.ID)+"/start", nil, ""); err != nil || code >= 400 {
			msg := fmt.Sprintf("启动新容器失败: %v %s", err, strings.TrimSpace(string(raw)))
			logFn(fmt.Sprintf("[%s] %s", c.Name, msg))
			if opts.AutoRollback {
				return rollbackStandalone(created.ID, msg)
			}
			detail.Status = "failed"
			detail.Message = msg
			return detail, synoUsed, false
		}

		waitSec := opts.HealthWaitSeconds
		if waitSec <= 0 {
			waitSec = 45
		}
		if ok, reason := d.waitForContainerHealthy(ctx, c.Name, time.Duration(waitSec)*time.Second, logFn); !ok {
			logFn(fmt.Sprintf("[%s] 新容器健康校验失败: %s", c.Name, reason))
			if opts.AutoRollback {
				return rollbackStandalone(created.ID, "健康检查失败: "+reason)
			}
			detail.Status = "failed"
			detail.Message = "健康检查失败: " + reason
			return detail, synoUsed, false
		}
	}

	// Success: delete old rollback container and optionally prune old image
	_, _, _ = d.dockerAPI(ctx, http.MethodDelete, "/containers/"+url.PathEscape(oldInspect.ID), nil, "")
	if opts.AutoPruneOldImage && c.ImageID != "" && c.ImageID != newImg.ID {
		_ = exec.CommandContext(ctx, d.DockerBin, "rmi", c.ImageID).Run()
		logFn(fmt.Sprintf("[%s] 已清理旧镜像 %s", c.Name, shortID(c.ImageID)))
	}

	detail.Status = "updated"
	detail.Message = fmt.Sprintf("已更新 %s -> %s", shortID(c.ImageID), shortID(newImg.ID))
	logFn(fmt.Sprintf("[%s] 独立容器更新成功并校验健康！", c.Name))
	return detail, synoUsed, false
}

func buildCreatePayload(old *dockerContainerInspect, newImage string) (map[string]any, map[string]map[string]any) {
	cfg := map[string]any{}
	for k, v := range old.Config {
		cfg[k] = v
	}
	cfg["Image"] = newImage
	// If Hostname was auto-generated from old container's 12-char short ID, let Docker generate a fresh one
	if hn, ok := cfg["Hostname"].(string); ok && len(old.ID) >= 12 && hn == old.ID[:12] {
		delete(cfg, "Hostname")
	}

	hc := map[string]any{}
	for k, v := range old.HostConfig {
		hc[k] = v
	}

	extraNets := map[string]map[string]any{}
	netMode, _ := hc["NetworkMode"].(string)
	if netMode != "host" && netMode != "none" && !strings.HasPrefix(netMode, "container:") && len(old.NetworkSettings.Networks) > 0 {
		endpoints := map[string]any{}
		firstDone := false
		for netName, ep := range old.NetworkSettings.Networks {
			cleanEP := map[string]any{}
			if aliases, ok := ep["Aliases"]; ok && aliases != nil {
				cleanEP["Aliases"] = aliases
			}
			if ipam, ok := ep["IPAMConfig"]; ok && ipam != nil {
				cleanEP["IPAMConfig"] = ipam
			}
			if !firstDone && (netMode == "" || netMode == "default" || netMode == netName) {
				endpoints[netName] = cleanEP
				firstDone = true
			} else if !firstDone {
				endpoints[netName] = cleanEP
				firstDone = true
			} else {
				extraNets[netName] = cleanEP
			}
		}
		if len(endpoints) > 0 {
			cfg["NetworkingConfig"] = map[string]any{
				"EndpointsConfig": endpoints,
			}
		}
	}
	cfg["HostConfig"] = hc
	return cfg, extraNets
}

func (d *DirectExecutor) waitForContainerHealthy(ctx context.Context, containerName string, timeout time.Duration, logFn func(string)) (bool, string) {
	if timeout < 10*time.Second {
		timeout = 10 * time.Second
	}
	deadline := time.Now().Add(timeout)
	stableSince := time.Time{}

	for time.Now().Before(deadline) {
		ci, err := d.inspectContainer(ctx, containerName)
		if err != nil {
			return false, fmt.Sprintf("查询容器状态失败: %v", err)
		}
		if ci.State.Restarting {
			return false, fmt.Sprintf("容器反复重启 (RestartCount=%d)", ci.RestartCount)
		}
		if !ci.State.Running {
			return false, fmt.Sprintf("容器已退出 (Status=%s, ExitCode=%d)", ci.State.Status, ci.State.ExitCode)
		}
		if ci.State.Health != nil {
			switch ci.State.Health.Status {
			case "healthy":
				return true, "healthy"
			case "unhealthy":
				return false, "健康检查返回 unhealthy"
			}
		} else {
			if stableSince.IsZero() {
				stableSince = time.Now()
			}
			if time.Since(stableSince) >= 8*time.Second {
				if ci.RestartCount > 0 {
					return false, fmt.Sprintf("启动后发生重启 (RestartCount=%d)", ci.RestartCount)
				}
				return true, "running"
			}
		}
		select {
		case <-ctx.Done():
			return false, "操作被取消"
		case <-time.After(2 * time.Second):
		}
	}
	// Timeout reached: check final state
	ci, err := d.inspectContainer(ctx, containerName)
	if err == nil && ci.State.Running && !ci.State.Restarting {
		if ci.State.Health == nil || ci.State.Health.Status != "unhealthy" {
			if logFn != nil {
				logFn(fmt.Sprintf("[%s] 等待健康检查超时，但容器保持运行中，判定通过", containerName))
			}
			return true, "running (health timeout)"
		}
	}
	return false, "等待健康检查超时"
}

func summarizeResult(res *UpdateResult, applyUpdate bool) {
	var updated, avail, failed, rolledBack, skipped, upToDate int
	for _, it := range res.Items {
		switch it.Status {
		case "updated":
			updated++
		case "available":
			avail++
		case "failed":
			failed++
		case "rolled_back":
			rolledBack++
		case "skipped":
			skipped++
		case "up_to_date":
			upToDate++
		}
	}
	switch {
	case rolledBack > 0:
		res.Status = "rolled_back"
		res.Summary = fmt.Sprintf("已回滚 %d 项，成功 %d 项，失败 %d 项", rolledBack, updated, failed)
	case failed > 0:
		res.Status = "failed"
		res.Summary = fmt.Sprintf("失败 %d 项，更新 %d 项，最新 %d 项", failed, updated, upToDate)
	case updated > 0:
		res.Status = "updated"
		res.Summary = fmt.Sprintf("成功更新 %d 项（最新 %d，跳过 %d）", updated, upToDate, skipped)
	case avail > 0:
		res.Status = "available"
		res.Summary = fmt.Sprintf("发现 %d 项可用更新（最新 %d，跳过 %d）", avail, upToDate, skipped)
	case skipped > 0 && upToDate == 0:
		res.Status = "skipped"
		res.Summary = fmt.Sprintf("已跳过 %d 项", skipped)
	default:
		res.Status = "up_to_date"
		if applyUpdate {
			res.Summary = fmt.Sprintf("全部 %d 项已是最新，无需重建", upToDate)
		} else {
			res.Summary = fmt.Sprintf("检查完成，%d 项均为最新", upToDate)
		}
	}
}

func shortID(s string) string {
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func sanitizeTag(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "container"
	}
	return strconv.QuoteToASCII(b.String())[1 : len(strconv.QuoteToASCII(b.String()))-1]
}
