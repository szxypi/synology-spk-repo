package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"syno-root-auth/internal/protocol"
)

type BrokerClient struct {
	sockPath string
	http     *http.Client
}

func NewBrokerClient(sockPath string) *BrokerClient {
	if sockPath == "" {
		sockPath = protocol.DefaultBrokerSock
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		},
	}
	return &BrokerClient{
		sockPath: sockPath,
		http:     &http.Client{Transport: tr, Timeout: 660 * time.Second},
	}
}

func (c *BrokerClient) Status(ctx context.Context) (protocol.BrokerStatusResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/status", nil)
	if err != nil {
		return protocol.BrokerStatusResponse{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return protocol.BrokerStatusResponse{}, fmt.Errorf("无法连接 SynoRootAuth Broker (%s): %w", c.sockPath, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return protocol.BrokerStatusResponse{}, err
	}
	var out protocol.BrokerStatusResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return protocol.BrokerStatusResponse{}, err
	}
	return out, nil
}

func (c *BrokerClient) Exec(ctx context.Context, reqBody protocol.BrokerExecRequest) (protocol.BrokerExecResponse, error) {
	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return protocol.BrokerExecResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/exec", bytes.NewReader(rawReq))
	if err != nil {
		return protocol.BrokerExecResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return protocol.BrokerExecResponse{}, fmt.Errorf("无法连接 SynoRootAuth Broker (%s): %w", c.sockPath, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return protocol.BrokerExecResponse{}, err
	}
	var out protocol.BrokerExecResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return protocol.BrokerExecResponse{}, fmt.Errorf("invalid broker response (%d): %s", resp.StatusCode, string(raw))
	}
	return out, nil
}
