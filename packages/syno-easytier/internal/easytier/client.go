package easytier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client wraps easytier-core validation and easytier-cli RPC queries/commands.
type Client struct {
	CoreBin string
	CLIBin  string
}

func NewClient(coreBin, cliBin string) *Client {
	return &Client{
		CoreBin: coreBin,
		CLIBin:  cliBin,
	}
}

func (c *Client) CoreVersion(ctx context.Context) string {
	out, err := c.runCmd(ctx, 5*time.Second, c.CoreBin, "--version")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (c *Client) CLIVersion(ctx context.Context) string {
	out, err := c.runCmd(ctx, 5*time.Second, c.CLIBin, "--version")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// CheckConfig runs `easytier-core --check-config -c <tmpfile>` to validate TOML syntax and semantics.
func (c *Client) CheckConfig(ctx context.Context, tomlContent string) error {
	tmp, err := os.CreateTemp("", "et-check-*.toml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.WriteString(tomlContent); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		return err
	}

	out, err := c.runCmd(ctx, 10*time.Second, c.CoreBin, "--check-config", "-c", tmpName)
	if err != nil {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("配置校验失败: %s", msg)
	}
	return nil
}

// NodeInfo matches `easytier-cli -o json node`.
type NodeInfo struct {
	PeerID               uint64          `json:"peer_id"`
	IPv4Addr             string          `json:"ipv4_addr"`
	ProxyCIDRs           []string        `json:"proxy_cidrs"`
	Hostname             string          `json:"hostname"`
	StunInfo             *StunInfo       `json:"stun_info"`
	InstID               string          `json:"inst_id"`
	Listeners            []string        `json:"listeners"`
	Config               string          `json:"config,omitempty"`
	Version              string          `json:"version"`
	FeatureFlag          map[string]bool `json:"feature_flag"`
	PublicIPv6Addr       any             `json:"public_ipv6_addr"`
	IPv6PublicAddrPrefix any             `json:"ipv6_public_addr_prefix"`
}

type StunInfo struct {
	UDPNatType     int      `json:"udp_nat_type"`
	TCPNatType     int      `json:"tcp_nat_type"`
	LastUpdateTime int64    `json:"last_update_time"`
	PublicIP       []string `json:"public_ip"`
	MinPort        int      `json:"min_port"`
	MaxPort        int      `json:"max_port"`
	UDPNatName     string   `json:"udp_nat_name,omitempty"`
	TCPNatName     string   `json:"tcp_nat_name,omitempty"`
}

// UnmarshalJSON accepts both EasyTier v2.6.x numeric fields and v2.7.x string fields.
func (s *StunInfo) UnmarshalJSON(data []byte) error {
	var raw struct {
		UDPNatType     json.RawMessage `json:"udp_nat_type"`
		TCPNatType     json.RawMessage `json:"tcp_nat_type"`
		LastUpdateTime json.RawMessage `json:"last_update_time"`
		PublicIP       []string        `json:"public_ip"`
		MinPort        int             `json:"min_port"`
		MaxPort        int             `json:"max_port"`
		UDPNatName     string          `json:"udp_nat_name"`
		TCPNatName     string          `json:"tcp_nat_name"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	udpCode, udpName, err := parseNatType(raw.UDPNatType)
	if err != nil {
		return fmt.Errorf("udp_nat_type: %w", err)
	}
	tcpCode, tcpName, err := parseNatType(raw.TCPNatType)
	if err != nil {
		return fmt.Errorf("tcp_nat_type: %w", err)
	}
	lastUpdate, err := parseFlexInt64(raw.LastUpdateTime)
	if err != nil {
		return fmt.Errorf("last_update_time: %w", err)
	}
	s.UDPNatType = udpCode
	s.TCPNatType = tcpCode
	s.LastUpdateTime = lastUpdate
	s.PublicIP = raw.PublicIP
	s.MinPort = raw.MinPort
	s.MaxPort = raw.MaxPort
	s.UDPNatName = udpName
	if raw.UDPNatName != "" {
		s.UDPNatName = raw.UDPNatName
	}
	s.TCPNatName = tcpName
	if raw.TCPNatName != "" {
		s.TCPNatName = raw.TCPNatName
	}
	return nil
}

// PeerRow matches `easytier-cli -o json peer`.
type PeerRow struct {
	CIDR        string `json:"cidr"`
	IPv4        string `json:"ipv4"`
	Hostname    string `json:"hostname"`
	Cost        string `json:"cost"`
	LatMs       string `json:"lat_ms"`
	LossRate    string `json:"loss_rate"`
	RxBytes     string `json:"rx_bytes"`
	TxBytes     string `json:"tx_bytes"`
	TunnelProto string `json:"tunnel_proto"`
	NatType     string `json:"nat_type"`
	ID          string `json:"id"`
	Version     string `json:"version"`
}

// RouteRow matches `easytier-cli -o json route`.
type RouteRow struct {
	IPv4                    string  `json:"ipv4"`
	Hostname                string  `json:"hostname"`
	ProxyCIDRs              string  `json:"proxy_cidrs"`
	NextHopIPv4             string  `json:"next_hop_ipv4"`
	NextHopHostname         string  `json:"next_hop_hostname"`
	NextHopLat              float64 `json:"next_hop_lat"`
	PathLen                 int     `json:"path_len"`
	PathLatency             int     `json:"path_latency"`
	NextHopIPv4LatFirst     string  `json:"next_hop_ipv4_lat_first"`
	NextHopHostnameLatFirst string  `json:"next_hop_hostname_lat_first"`
	PathLenLatFirst         int     `json:"path_len_lat_first"`
	PathLatencyLatFirst     int     `json:"path_latency_lat_first"`
	Version                 string  `json:"version"`
}

// StatMetric matches `easytier-cli -o json stats`.
type StatMetric struct {
	Name   string            `json:"name"`
	Value  uint64            `json:"value"`
	Labels map[string]string `json:"labels"`
}

// UnmarshalJSON accepts uint64 numbers (v2.6.x) as well as numeric strings and null (v2.7.x).
func (m *StatMetric) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name   string            `json:"name"`
		Value  json.RawMessage   `json:"value"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	val, err := parseFlexUint64(raw.Value)
	if err != nil {
		return fmt.Errorf("stat %q value: %w", raw.Name, err)
	}
	m.Name = raw.Name
	m.Value = val
	m.Labels = raw.Labels
	return nil
}

// NatTypeName maps EasyTier protobuf NatType enum ints to readable labels.
func NatTypeName(t int) string {
	switch t {
	case 0:
		return "Unknown"
	case 1:
		return "OpenInternet"
	case 2:
		return "NoPAT"
	case 3:
		return "FullCone"
	case 4:
		return "Restricted"
	case 5:
		return "PortRestricted"
	case 6:
		return "Symmetric"
	case 7:
		return "SymUdpFirewall"
	case 8:
		return "SymmetricEasyInc"
	case 9:
		return "SymmetricEasyDec"
	default:
		return fmt.Sprintf("Type(%d)", t)
	}
}

var natTypeCodes = map[string]int{
	"Unknown":          0,
	"OpenInternet":     1,
	"NoPAT":            2,
	"FullCone":         3,
	"Restricted":       4,
	"PortRestricted":   5,
	"Symmetric":        6,
	"SymUdpFirewall":   7,
	"SymmetricEasyInc": 8,
	"SymmetricEasyDec": 9,
}

func parseNatType(raw json.RawMessage) (int, string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, "Unknown", nil
	}
	var num int
	if err := json.Unmarshal(raw, &num); err == nil {
		return num, NatTypeName(num), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, "", err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, "Unknown", nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, NatTypeName(n), nil
	}
	if code, ok := natTypeCodes[s]; ok {
		return code, s, nil
	}
	return 0, s, nil
}

func parseFlexInt64(raw json.RawMessage) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, err
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return 0, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

func parseFlexUint64(raw json.RawMessage) (uint64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil
	}
	var n uint64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, err
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "null" {
		return 0, nil
	}
	return strconv.ParseUint(s, 10, 64)
}

var secretLineRe = regexp.MustCompile(`(?m)^(\s*(?:network_secret|local_private_key)\s*=\s*")[^"]*(")`)

// MaskSecrets redacts sensitive fields from TOML strings for display in monitoring views.
func MaskSecrets(toml string) string {
	return secretLineRe.ReplaceAllString(toml, `${1}********${2}`)
}

func (c *Client) GetNode(ctx context.Context, rpcPortal string) (*NodeInfo, error) {
	out, err := c.runCLI(ctx, 5*time.Second, rpcPortal, "-o", "json", "node")
	if err != nil {
		return nil, err
	}
	var node NodeInfo
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		return nil, fmt.Errorf("parse node json: %w", err)
	}
	if node.StunInfo != nil {
		if node.StunInfo.UDPNatName == "" {
			node.StunInfo.UDPNatName = NatTypeName(node.StunInfo.UDPNatType)
		}
		if node.StunInfo.TCPNatName == "" {
			node.StunInfo.TCPNatName = NatTypeName(node.StunInfo.TCPNatType)
		}
	}
	node.Config = MaskSecrets(node.Config)
	return &node, nil
}

func (c *Client) GetPeers(ctx context.Context, rpcPortal string) ([]PeerRow, error) {
	out, err := c.runCLI(ctx, 5*time.Second, rpcPortal, "-o", "json", "peer")
	if err != nil {
		return nil, err
	}
	var rows []PeerRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return nil, fmt.Errorf("parse peer json: %w", err)
	}
	return rows, nil
}

func (c *Client) GetRoutes(ctx context.Context, rpcPortal string) ([]RouteRow, error) {
	out, err := c.runCLI(ctx, 5*time.Second, rpcPortal, "-o", "json", "route")
	if err != nil {
		return nil, err
	}
	var rows []RouteRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return nil, fmt.Errorf("parse route json: %w", err)
	}
	return rows, nil
}

func (c *Client) GetStats(ctx context.Context, rpcPortal string) ([]StatMetric, error) {
	out, err := c.runCLI(ctx, 5*time.Second, rpcPortal, "-o", "json", "stats")
	if err != nil {
		return nil, err
	}
	var rows []StatMetric
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return nil, fmt.Errorf("parse stats json: %w", err)
	}
	return rows, nil
}

func (c *Client) GetPrometheus(ctx context.Context, rpcPortal string) (string, error) {
	return c.runCLI(ctx, 5*time.Second, rpcPortal, "stats", "prometheus")
}

func (c *Client) GetJSONRaw(ctx context.Context, rpcPortal string, args ...string) (json.RawMessage, error) {
	full := append([]string{"-o", "json"}, args...)
	out, err := c.runCLI(ctx, 6*time.Second, rpcPortal, full...)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(out)
	if !json.Valid([]byte(trimmed)) {
		b, _ := json.Marshal(map[string]string{"raw": trimmed})
		return b, nil
	}
	return json.RawMessage(trimmed), nil
}

func (c *Client) RunStunTest(ctx context.Context, rpcPortal string) (string, error) {
	return c.runCLI(ctx, 20*time.Second, rpcPortal, "stun")
}

func (c *Client) AddConnector(ctx context.Context, rpcPortal, uri string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "connector", "add", uri)
}

func (c *Client) RemoveConnector(ctx context.Context, rpcPortal, uri string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "connector", "remove", uri)
}

func (c *Client) AddMappedListener(ctx context.Context, rpcPortal, uri string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "mapped-listener", "add", uri)
}

func (c *Client) RemoveMappedListener(ctx context.Context, rpcPortal, uri string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "mapped-listener", "remove", uri)
}

func (c *Client) AddPortForward(ctx context.Context, rpcPortal, proto, bindAddr, dstAddr string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "port-forward", "add", proto, bindAddr, dstAddr)
}

func (c *Client) RemovePortForward(ctx context.Context, rpcPortal, proto, bindAddr, dstAddr string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "port-forward", "remove", proto, bindAddr, dstAddr)
}

func (c *Client) SetLoggerLevel(ctx context.Context, rpcPortal, level string) (string, error) {
	return c.runCLI(ctx, 6*time.Second, rpcPortal, "logger", "set", level)
}

func (c *Client) SetWhitelist(ctx context.Context, rpcPortal, proto string, ports []string) (string, error) {
	var sub string
	switch strings.ToLower(proto) {
	case "tcp":
		if len(ports) == 0 {
			return c.runCLI(ctx, 6*time.Second, rpcPortal, "whitelist", "clear-tcp")
		}
		sub = "set-tcp"
	case "udp":
		if len(ports) == 0 {
			return c.runCLI(ctx, 6*time.Second, rpcPortal, "whitelist", "clear-udp")
		}
		sub = "set-udp"
	default:
		return "", fmt.Errorf("不支持的协议: %s", proto)
	}
	args := append([]string{"whitelist", sub}, ports...)
	return c.runCLI(ctx, 6*time.Second, rpcPortal, args...)
}

func (c *Client) runCLI(ctx context.Context, timeout time.Duration, rpcPortal string, args ...string) (string, error) {
	if rpcPortal == "" {
		rpcPortal = "127.0.0.1:15888"
	}
	full := append([]string{"-p", rpcPortal}, args...)
	return c.runCmd(ctx, timeout, c.CLIBin, full...)
}

func (c *Client) runCmd(ctx context.Context, timeout time.Duration, bin string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText == "" {
			errText = strings.TrimSpace(stdout.String())
		}
		if errText != "" {
			return errText, fmt.Errorf("%w: %s", err, errText)
		}
		return "", err
	}
	return stdout.String(), nil
}
