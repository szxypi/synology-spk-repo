package pve

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"syno-pve-backup/internal/config"
)

type VMInfo struct {
	VMID      int     `json:"vmid"`
	Name      string  `json:"name"`
	Type      string  `json:"type"` // "qemu" or "lxc"
	Node      string  `json:"node"`
	Status    string  `json:"status"`
	MaxCPU    int     `json:"maxcpu"`
	CPU       float64 `json:"cpu"`
	MaxMem    int64   `json:"maxmem"`
	Mem       int64   `json:"mem"`
	MaxDisk   int64   `json:"maxdisk"`
	Uptime    int64   `json:"uptime"`
	Template  int     `json:"template"`
	Tags      string  `json:"tags,omitempty"`
}

type StorageInfo struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Active  int    `json:"active"`
	Total   int64  `json:"total"`
	Used    int64  `json:"used"`
	Avail   int64  `json:"avail"`
}

type NodeStatus struct {
	Version    string `json:"version"`
	Source     string `json:"source"` // "api" or "ssh"
	APIError   string `json:"api_error,omitempty"`
	SSHError   string `json:"ssh_error,omitempty"`
	VMCount    int    `json:"vm_count"`
	Reachable  bool   `json:"reachable"`
}

type Client struct {
	km *KeyManager
}

func NewClient(km *KeyManager) *Client {
	return &Client{km: km}
}

func (c *Client) KeyManager() *KeyManager { return c.km }

func (c *Client) httpClient(insecureTLS bool) *http.Client {
	return &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: insecureTLS, //nolint:gosec // user-controlled toggle for self-signed PVE certs
			},
		},
	}
}

func (c *Client) apiGet(ctx context.Context, node config.Node, path string, out any) error {
	if strings.TrimSpace(node.APITokenID) == "" || strings.TrimSpace(node.APITokenSecret) == "" {
		return errors.New("未配置 PVE API Token")
	}
	endpoint := strings.TrimRight(node.APIURL, "/") + "/api2/json" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", strings.TrimSpace(node.APITokenID), strings.TrimSpace(node.APITokenSecret)))
	resp, err := c.httpClient(node.InsecureTLS).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("PVE API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return err
	}
	return json.Unmarshal(env.Data, out)
}

func (c *Client) ListVMs(ctx context.Context, node config.Node) ([]VMInfo, string, error) {
	var vms []VMInfo
	var apiErr error
	if node.APITokenID != "" && node.APITokenSecret != "" {
		if err := c.apiGet(ctx, node, "/cluster/resources?type=vm", &vms); err == nil {
			sortVMs(vms)
			return vms, "api", nil
		} else {
			apiErr = err
		}
	}
	raw, errOut, sshErr := c.km.RunSSH(ctx, node, "pvesh get /cluster/resources --type vm --output-format json")
	if sshErr != nil {
		if apiErr != nil {
			return nil, "", fmt.Errorf("API 失败 (%v)；SSH 失败 (%v %s)", apiErr, sshErr, strings.TrimSpace(string(errOut)))
		}
		return nil, "", fmt.Errorf("SSH 获取虚拟机列表失败: %v %s", sshErr, strings.TrimSpace(string(errOut)))
	}
	if err := json.Unmarshal(raw, &vms); err != nil {
		return nil, "", fmt.Errorf("解析虚拟机 JSON 失败: %w", err)
	}
	sortVMs(vms)
	return vms, "ssh", nil
}

func sortVMs(vms []VMInfo) {
	sort.Slice(vms, func(i, j int) bool {
		return vms[i].VMID < vms[j].VMID
	})
}

func (c *Client) ListStorages(ctx context.Context, node config.Node) ([]StorageInfo, error) {
	var storages []StorageInfo
	if node.APITokenID != "" && node.APITokenSecret != "" {
		if err := c.apiGet(ctx, node, "/cluster/resources?type=storage", &storages); err == nil {
			return storages, nil
		}
	}
	raw, errOut, err := c.km.RunSSH(ctx, node, "pvesh get /cluster/resources --type storage --output-format json")
	if err != nil {
		return nil, fmt.Errorf("获取存储列表失败: %v %s", err, strings.TrimSpace(string(errOut)))
	}
	if err := json.Unmarshal(raw, &storages); err != nil {
		return nil, err
	}
	return storages, nil
}

func (c *Client) TestNode(ctx context.Context, node config.Node) NodeStatus {
	st := NodeStatus{}
	if node.APITokenID != "" && node.APITokenSecret != "" {
		var ver struct {
			Version string `json:"version"`
			Release string `json:"release"`
		}
		if err := c.apiGet(ctx, node, "/version", &ver); err != nil {
			st.APIError = err.Error()
		} else {
			st.Version = "pve-manager/" + ver.Version
			st.Source = "api"
			st.Reachable = true
		}
	}
	if pveVer, err := c.km.TestSSH(ctx, node); err != nil {
		st.SSHError = err.Error()
	} else {
		st.Version = pveVer
		st.Source = "ssh"
		st.Reachable = true
	}
	if st.Reachable {
		if vms, src, err := c.ListVMs(ctx, node); err == nil {
			st.VMCount = len(vms)
			if st.Source == "" {
				st.Source = src
			}
		}
	}
	return st
}
