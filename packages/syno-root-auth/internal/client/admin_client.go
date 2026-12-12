package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"syno-root-auth/internal/protocol"
)

type AdminClient struct {
	sockPath string
	http     *http.Client
}

func NewAdminClient(sockPath string) *AdminClient {
	if sockPath == "" {
		sockPath = protocol.DefaultAdminSock
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		},
	}
	return &AdminClient{
		sockPath: sockPath,
		http:     &http.Client{Transport: tr, Timeout: 120 * time.Second},
	}
}

func (c *AdminClient) doJSON(ctx context.Context, method, path string, reqBody, respBody any) (int, error) {
	var body io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, body)
	if err != nil {
		return 0, err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		var errMap map[string]string
		if json.Unmarshal(raw, &errMap) == nil && errMap["error"] != "" {
			return resp.StatusCode, fmt.Errorf("%s", errMap["error"])
		}
		return resp.StatusCode, fmt.Errorf("daemon HTTP %d: %s", resp.StatusCode, string(raw))
	}
	if respBody != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, respBody); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func (c *AdminClient) Status(ctx context.Context) (protocol.DaemonStatus, error) {
	var out protocol.DaemonStatus
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/status", nil, &out)
	return out, err
}

func (c *AdminClient) VerifyDSMAuth(ctx context.Context, cookieID, remoteAddr string) (protocol.DSMAuthCheckResponse, error) {
	var out protocol.DSMAuthCheckResponse
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/dsm-auth", protocol.DSMAuthCheckRequest{
		CookieID:   cookieID,
		RemoteAddr: remoteAddr,
	}, &out)
	return out, err
}

func (c *AdminClient) UpdateSettings(ctx context.Context, req protocol.SettingsUpdateRequest) (map[string]any, error) {
	var out map[string]any
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/settings", req, &out)
	return out, err
}

func (c *AdminClient) ListPackages(ctx context.Context) ([]protocol.PackageInfo, error) {
	var out struct {
		Packages []protocol.PackageInfo `json:"packages"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/packages", nil, &out)
	return out.Packages, err
}

func (c *AdminClient) ApplyNativeRoot(ctx context.Context, req protocol.NativeRootActionRequest) (map[string]any, error) {
	var out map[string]any
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/packages/native-root", req, &out)
	return out, err
}

func (c *AdminClient) Reconcile(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/packages/reconcile", nil, nil)
	return err
}

func (c *AdminClient) ListPackageBinaries(ctx context.Context, pkg string) ([]string, error) {
	var out struct {
		Binaries []string `json:"binaries"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/packages/binaries?package="+url.QueryEscape(pkg), nil, &out)
	return out.Binaries, err
}

func (c *AdminClient) ListPolicies(ctx context.Context) ([]protocol.BrokerPolicy, error) {
	var out struct {
		Policies []protocol.BrokerPolicy `json:"policies"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/policies", nil, &out)
	return out.Policies, err
}

func (c *AdminClient) UpsertPolicy(ctx context.Context, p protocol.BrokerPolicy) (protocol.BrokerPolicy, error) {
	var out protocol.BrokerPolicy
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/policies", p, &out)
	return out, err
}

func (c *AdminClient) DeletePolicy(ctx context.Context, pkg, operator string) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/admin/policies/"+url.PathEscape(pkg)+"?operator="+url.QueryEscape(operator), nil, nil)
	return err
}

func (c *AdminClient) ListPending(ctx context.Context) ([]protocol.PendingRequest, error) {
	var out struct {
		Pending []protocol.PendingRequest `json:"pending"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/pending", nil, &out)
	return out.Pending, err
}

func (c *AdminClient) DecidePending(ctx context.Context, id string, dec protocol.ApproveDecisionRequest) (protocol.PendingRequest, error) {
	var out protocol.PendingRequest
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/pending/"+url.PathEscape(id)+"/decide", dec, &out)
	return out, err
}

func (c *AdminClient) ListScripts(ctx context.Context, includeContent bool) ([]protocol.ScriptEntry, error) {
	q := ""
	if includeContent {
		q = "?content=1"
	}
	var out struct {
		Scripts []protocol.ScriptEntry `json:"scripts"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/scripts"+q, nil, &out)
	return out.Scripts, err
}

func (c *AdminClient) RunScript(ctx context.Context, req protocol.ScriptRunRequest) (map[string]any, error) {
	var out map[string]any
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/scripts/run", req, &out)
	return out, err
}

func (c *AdminClient) ListCapabilities(ctx context.Context) ([]protocol.CapabilityRule, error) {
	var out struct {
		Capabilities []protocol.CapabilityRule `json:"capabilities"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/capabilities", nil, &out)
	return out.Capabilities, err
}

func (c *AdminClient) ApplyCapability(ctx context.Context, req protocol.CapabilityActionRequest) (protocol.CapabilityRule, error) {
	var out protocol.CapabilityRule
	_, err := c.doJSON(ctx, http.MethodPost, "/admin/capabilities", req, &out)
	return out, err
}

func (c *AdminClient) QueryAudit(ctx context.Context, limit int, category, target string) ([]protocol.AuditEvent, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", limit))
	}
	if category != "" {
		q.Set("category", category)
	}
	if target != "" {
		q.Set("target", target)
	}
	var out struct {
		Events []protocol.AuditEvent `json:"events"`
	}
	_, err := c.doJSON(ctx, http.MethodGet, "/admin/audit?"+q.Encode(), nil, &out)
	return out.Events, err
}
