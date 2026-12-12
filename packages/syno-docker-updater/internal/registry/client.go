package registry

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"syno-docker-updater/internal/config"
)

const (
	acceptManifests = "application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"
	acceptSingle    = "application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"
)

// ImageRef represents a parsed Docker image reference.
type ImageRef struct {
	Raw          string // original input
	Registry     string // normalized host for matching, e.g. "docker.io", "ghcr.io"
	APIHost      string // actual Registry V2 host, e.g. "registry-1.docker.io"
	Repository   string // e.g. "library/nginx" or "aethersailor/subconverter-extended"
	Tag          string // e.g. "latest"
	Digest       string // optional "@sha256:..."
	CanonicalTag string // e.g. "ghcr.io/aethersailor/subconverter-extended:latest"
}

func ParseImageRef(raw string) ImageRef {
	raw = strings.TrimSpace(raw)
	ref := ImageRef{Raw: raw}
	work := raw
	if idx := strings.Index(work, "@"); idx >= 0 {
		ref.Digest = work[idx+1:]
		work = work[:idx]
	}

	// Split registry host if first segment has a dot, colon, or is "localhost"
	slash := strings.Index(work, "/")
	if slash > 0 && (strings.ContainsAny(work[:slash], ".:") || work[:slash] == "localhost") {
		ref.Registry = strings.ToLower(work[:slash])
		work = work[slash+1:]
	} else {
		ref.Registry = "docker.io"
	}

	// Split tag (after last slash so port in registry is ignored)
	lastSlash := strings.LastIndex(work, "/")
	if colon := strings.LastIndex(work, ":"); colon > lastSlash {
		ref.Tag = work[colon+1:]
		work = work[:colon]
	} else if ref.Digest == "" {
		ref.Tag = "latest"
	}

	if ref.Registry == "docker.io" || ref.Registry == "index.docker.io" || ref.Registry == "registry-1.docker.io" {
		ref.Registry = "docker.io"
		ref.APIHost = "registry-1.docker.io"
		if !strings.Contains(work, "/") {
			work = "library/" + work
		}
	} else {
		ref.APIHost = ref.Registry
	}
	ref.Repository = work

	tagPart := ref.Tag
	if tagPart == "" {
		tagPart = "latest"
	}
	if ref.Registry == "docker.io" {
		repoShort := strings.TrimPrefix(ref.Repository, "library/")
		ref.CanonicalTag = repoShort + ":" + tagPart
	} else {
		ref.CanonicalTag = ref.Registry + "/" + ref.Repository + ":" + tagPart
	}
	return ref
}

var (
	rePinnedVersion = regexp.MustCompile(`(?i)^v?\d+(\.\d+){0,3}([-._](alpine|slim|bullseye|bookworm|jammy|focal|lts|rc\d*|beta\d*|alpha\d*))?$`)
	reDatePin       = regexp.MustCompile(`^\d{4}[-.]\d{2}([-.]\d{2})?$`)
	reRollingWords  = map[string]bool{
		"latest": true, "release": true, "stable": true, "main": true, "master": true,
		"edge": true, "nightly": true, "dev": true, "beta": true, "canary": true,
		"alpine": true, "slim": true,
	}
)

// IsPinnedTag returns true if the tag looks like an immutable version pin (e.g. v1.55.0, 14, 16-alpine, 1.1.16)
// rather than a rolling tag (e.g. latest, release, onnx-latest, stable).
func IsPinnedTag(tag string) bool {
	t := strings.ToLower(strings.TrimSpace(tag))
	if t == "" {
		return false
	}
	if reRollingWords[t] {
		return false
	}
	if strings.HasSuffix(t, "-latest") || strings.HasPrefix(t, "latest-") || strings.HasSuffix(t, "-release") {
		return false
	}
	return rePinnedVersion.MatchString(t) || reDatePin.MatchString(t)
}

// MatchProxy resolves the proxy URL for a given registry host using ProxyConfig.
// Returns "" for direct connection.
func MatchProxy(cfg config.ProxyConfig, registryHost string) string {
	host := strings.ToLower(strings.TrimSpace(registryHost))
	if host == "registry-1.docker.io" || host == "index.docker.io" {
		host = "docker.io"
	}
	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		pat := strings.ToLower(strings.TrimSpace(r.RegistryPattern))
		if pat == "" {
			continue
		}
		if matchHostPattern(pat, host) {
			p := strings.TrimSpace(r.ProxyURL)
			if p == "" || strings.EqualFold(p, "DIRECT") {
				return ""
			}
			return p
		}
	}
	p := strings.TrimSpace(cfg.DefaultProxy)
	if p == "" || strings.EqualFold(p, "DIRECT") {
		return ""
	}
	return p
}

func matchHostPattern(pattern, host string) bool {
	if pattern == "*" || pattern == host {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:] // ".aliyuncs.com"
		return strings.HasSuffix(host, suffix) || host == pattern[2:]
	}
	ok, err := path.Match(pattern, host)
	return err == nil && ok
}

// RemoteDigestInfo contains digest details fetched from the registry.
type RemoteDigestInfo struct {
	IndexDigest    string // top-level manifest/index digest (matches Docker RepoDigests)
	PlatformDigest string // resolved platform manifest digest
	ConfigDigest   string // image config sha256 (matches Docker Image ID!)
	ProxyUsed      string
}

type Client struct {
	ProxyConfig config.ProxyConfig
}

func NewClient(proxyCfg config.ProxyConfig) *Client {
	return &Client{ProxyConfig: proxyCfg}
}

func (c *Client) httpClientForProxy(proxyURL string, timeout time.Duration) (*http.Client, error) {
	tr := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   12 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("无效代理地址 %q: %w", proxyURL, err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}

func (c *Client) schemeForHost(host string) string {
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") || strings.HasPrefix(host, "192.168.") {
		return "http"
	}
	return "https"
}

func (c *Client) doAuthed(ctx context.Context, hc *http.Client, method, rawURL, accept, bearerToken string) (*http.Response, string, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, bearerToken, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "SynoDockerUpdater/1.0")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, bearerToken, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, bearerToken, nil
	}
	wwwAuth := resp.Header.Get("Www-Authenticate")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	tok, err := fetchBearerToken(ctx, hc, wwwAuth)
	if err != nil {
		return nil, "", fmt.Errorf("registry 鉴权失败: %w", err)
	}
	req2, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, tok, err
	}
	if accept != "" {
		req2.Header.Set("Accept", accept)
	}
	req2.Header.Set("User-Agent", "SynoDockerUpdater/1.0")
	req2.Header.Set("Authorization", "Bearer "+tok)
	resp2, err := hc.Do(req2)
	return resp2, tok, err
}

func fetchBearerToken(ctx context.Context, hc *http.Client, wwwAuth string) (string, error) {
	wwwAuth = strings.TrimSpace(wwwAuth)
	if !strings.HasPrefix(strings.ToLower(wwwAuth), "bearer ") {
		return "", fmt.Errorf("不支持的鉴权方式: %s", wwwAuth)
	}
	params := parseAuthParams(wwwAuth[7:])
	realm := params["realm"]
	if realm == "" {
		return "", fmt.Errorf("缺少 realm: %s", wwwAuth)
	}
	u, err := url.Parse(realm)
	if err != nil {
		return "", err
	}
	q := u.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if sc := params["scope"]; sc != "" {
		q.Set("scope", sc)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "SynoDockerUpdater/1.0")
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tr struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", err
	}
	if tr.Token != "" {
		return tr.Token, nil
	}
	if tr.AccessToken != "" {
		return tr.AccessToken, nil
	}
	return "", fmt.Errorf("空 token 响应")
}

func parseAuthParams(s string) map[string]string {
	res := map[string]string{}
	re := regexp.MustCompile(`(\w+)="([^"]*)"`)
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		res[strings.ToLower(m[1])] = m[2]
	}
	return res
}

type manifestIndex struct {
	MediaType string `json:"mediaType"`
	Manifests []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
		Platform  struct {
			Architecture string `json:"architecture"`
			OS           string `json:"os"`
			Variant      string `json:"variant"`
		} `json:"platform"`
	} `json:"manifests"`
	Config struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"config"`
	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"layers"`
}

// GetRemoteDigest queries the remote registry for the image's manifest & config digest
// using the matching per-registry proxy rule.
func (c *Client) GetRemoteDigest(ctx context.Context, imageRef, osName, arch string) (*RemoteDigestInfo, error) {
	if osName == "" {
		osName = "linux"
	}
	if arch == "" {
		arch = "amd64"
	}
	ref := ParseImageRef(imageRef)
	proxyURL := MatchProxy(c.ProxyConfig, ref.Registry)
	hc, err := c.httpClientForProxy(proxyURL, 25*time.Second)
	if err != nil {
		return nil, err
	}
	scheme := c.schemeForHost(ref.APIHost)
	target := ref.Tag
	if ref.Digest != "" {
		target = ref.Digest
	}
	mURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, ref.APIHost, ref.Repository, target)
	resp, tok, err := c.doAuthed(ctx, hc, http.MethodGet, mURL, acceptManifests, "")
	if err != nil {
		if proxyURL == "" && ref.Registry == "docker.io" {
			return nil, fmt.Errorf("%w（提示：群晖直连 docker.io 受限，请在「全局设置 → 按镜像源配置拉取代理」启用 docker.io 代理）", err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("manifest HTTP %d (%s): %s", resp.StatusCode, ref.APIHost, strings.TrimSpace(string(body)))
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	topDigest := resp.Header.Get("Docker-Content-Digest")
	if topDigest == "" {
		sum := sha256.Sum256(rawBody)
		topDigest = "sha256:" + hex.EncodeToString(sum[:])
	}

	var idx manifestIndex
	if err := json.Unmarshal(rawBody, &idx); err != nil {
		return nil, fmt.Errorf("解析 manifest 失败: %w", err)
	}

	info := &RemoteDigestInfo{
		IndexDigest: topDigest,
		ProxyUsed:   proxyURL,
	}

	if len(idx.Manifests) > 0 {
		// Multi-arch manifest list / OCI index
		var chosen string
		for _, m := range idx.Manifests {
			if m.Platform.OS == osName && m.Platform.Architecture == arch {
				chosen = m.Digest
				break
			}
		}
		if chosen == "" {
			// Fallback to first non-attestation manifest
			for _, m := range idx.Manifests {
				if m.Platform.OS != "" && m.Platform.OS != "unknown" {
					chosen = m.Digest
					break
				}
			}
		}
		if chosen == "" {
			return info, nil
		}
		info.PlatformDigest = chosen
		pURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, ref.APIHost, ref.Repository, chosen)
		resp2, _, err := c.doAuthed(ctx, hc, http.MethodGet, pURL, acceptSingle, tok)
		if err != nil {
			return nil, err
		}
		defer resp2.Body.Close()
		if resp2.StatusCode == http.StatusOK {
			var single manifestIndex
			if json.NewDecoder(resp2.Body).Decode(&single) == nil {
				info.ConfigDigest = single.Config.Digest
			}
		}
		return info, nil
	}

	// Single-platform manifest
	info.PlatformDigest = topDigest
	info.ConfigDigest = idx.Config.Digest
	return info, nil
}

// PullImageToDockerLoadTar downloads an image directly via Registry V2 through `proxyURL`
// and writes a standard `docker load` compatible tar stream to `dst`.
// This enables true per-registry proxy pulls without restarting Synology's dockerd!
func (c *Client) PullImageToDockerLoadTar(ctx context.Context, imageRef, proxyURL, osName, arch string, dst io.Writer, logFn func(string)) error {
	if osName == "" {
		osName = "linux"
	}
	if arch == "" {
		arch = "amd64"
	}
	ref := ParseImageRef(imageRef)
	hc, err := c.httpClientForProxy(proxyURL, 15*time.Minute)
	if err != nil {
		return err
	}
	scheme := c.schemeForHost(ref.APIHost)
	target := ref.Tag
	if ref.Digest != "" {
		target = ref.Digest
	}
	mURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, ref.APIHost, ref.Repository, target)
	resp, tok, err := c.doAuthed(ctx, hc, http.MethodGet, mURL, acceptManifests, "")
	if err != nil {
		return err
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("manifest HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawBody)))
	}

	var m manifestIndex
	if err := json.Unmarshal(rawBody, &m); err != nil {
		return err
	}

	if len(m.Manifests) > 0 {
		var chosen string
		for _, item := range m.Manifests {
			if item.Platform.OS == osName && item.Platform.Architecture == arch {
				chosen = item.Digest
				break
			}
		}
		if chosen == "" {
			return fmt.Errorf("镜像 %s 未找到 %s/%s 架构 manifest", imageRef, osName, arch)
		}
		pURL := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, ref.APIHost, ref.Repository, chosen)
		resp2, tok2, err := c.doAuthed(ctx, hc, http.MethodGet, pURL, acceptSingle, tok)
		if err != nil {
			return err
		}
		tok = tok2
		body2, err := io.ReadAll(io.LimitReader(resp2.Body, 4<<20))
		resp2.Body.Close()
		if err != nil {
			return err
		}
		if resp2.StatusCode != http.StatusOK {
			return fmt.Errorf("platform manifest HTTP %d: %s", resp2.StatusCode, strings.TrimSpace(string(body2)))
		}
		m = manifestIndex{}
		if err := json.Unmarshal(body2, &m); err != nil {
			return err
		}
	}

	if m.Config.Digest == "" || len(m.Layers) == 0 {
		return fmt.Errorf("无效的镜像 manifest（缺少 config 或 layers）")
	}

	tw := tar.NewWriter(dst)
	defer tw.Close()

	// 1. Download config JSON blob
	cfgURL := fmt.Sprintf("%s://%s/v2/%s/blobs/%s", scheme, ref.APIHost, ref.Repository, m.Config.Digest)
	cfgResp, tok, err := c.doAuthed(ctx, hc, http.MethodGet, cfgURL, "", tok)
	if err != nil {
		return fmt.Errorf("下载 config blob 失败: %w", err)
	}
	cfgBytes, err := io.ReadAll(io.LimitReader(cfgResp.Body, 16<<20))
	cfgResp.Body.Close()
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 config blob HTTP %d: %v", cfgResp.StatusCode, err)
	}
	cfgHex := strings.TrimPrefix(m.Config.Digest, "sha256:")
	cfgFileName := cfgHex + ".json"
	if err := tw.WriteHeader(&tar.Header{
		Name:    cfgFileName,
		Mode:    0o644,
		Size:    int64(len(cfgBytes)),
		ModTime: time.Now(),
	}); err != nil {
		return err
	}
	if _, err := tw.Write(cfgBytes); err != nil {
		return err
	}

	// 2. Stream each layer blob into the docker-load tar
	layerPaths := make([]string, 0, len(m.Layers))
	for i, layer := range m.Layers {
		if logFn != nil {
			logFn(fmt.Sprintf("代理拉取层 %d/%d (%s, %.2f MB)", i+1, len(m.Layers), shortDigest(layer.Digest), float64(layer.Size)/(1024*1024)))
		}
		lURL := fmt.Sprintf("%s://%s/v2/%s/blobs/%s", scheme, ref.APIHost, ref.Repository, layer.Digest)
		lResp, tok2, err := c.doAuthed(ctx, hc, http.MethodGet, lURL, "", tok)
		if err != nil {
			return fmt.Errorf("下载 layer %s 失败: %w", layer.Digest, err)
		}
		tok = tok2
		if lResp.StatusCode != http.StatusOK {
			lResp.Body.Close()
			return fmt.Errorf("下载 layer %s HTTP %d", layer.Digest, lResp.StatusCode)
		}
		size := lResp.ContentLength
		if size < 0 {
			size = layer.Size
		}
		layerHex := strings.TrimPrefix(layer.Digest, "sha256:")
		layerName := fmt.Sprintf("blobs/sha256/%s", layerHex)
		if err := tw.WriteHeader(&tar.Header{
			Name:    layerName,
			Mode:    0o644,
			Size:    size,
			ModTime: time.Now(),
		}); err != nil {
			lResp.Body.Close()
			return err
		}
		if _, err := io.CopyN(tw, lResp.Body, size); err != nil {
			lResp.Body.Close()
			return fmt.Errorf("写入 layer %s 失败: %w", layer.Digest, err)
		}
		lResp.Body.Close()
		layerPaths = append(layerPaths, layerName)
	}

	// 3. Write docker-load manifest.json
	repoTag := ref.Raw
	if !strings.Contains(repoTag, ":") {
		repoTag = ref.CanonicalTag
	}
	dockerManifest := []map[string]any{
		{
			"Config":   cfgFileName,
			"RepoTags": []string{repoTag},
			"Layers":   layerPaths,
		},
	}
	mBytes, _ := json.Marshal(dockerManifest)
	if err := tw.WriteHeader(&tar.Header{
		Name:    "manifest.json",
		Mode:    0o644,
		Size:    int64(len(mBytes)),
		ModTime: time.Now(),
	}); err != nil {
		return err
	}
	if _, err := tw.Write(mBytes); err != nil {
		return err
	}
	return tw.Close()
}

func shortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}
