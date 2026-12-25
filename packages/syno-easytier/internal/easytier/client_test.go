package easytier

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskSecrets(t *testing.T) {
	in := `
[network_identity]
network_name = "scott-net"
network_secret = "super-secret-value"

[secure_mode]
enabled = true
local_private_key = "priv-key-123"
local_public_key = "pub-key-456"
`
	out := MaskSecrets(in)
	if strings.Contains(out, "super-secret-value") || strings.Contains(out, "priv-key-123") {
		t.Fatalf("secrets were not masked:\n%s", out)
	}
	if !strings.Contains(out, `network_name = "scott-net"`) || !strings.Contains(out, `local_public_key = "pub-key-456"`) {
		t.Fatalf("non-secret fields were altered:\n%s", out)
	}
}

func TestNatTypeName(t *testing.T) {
	cases := map[int]string{
		0: "Unknown",
		3: "FullCone",
		5: "PortRestricted",
		6: "Symmetric",
	}
	for k, want := range cases {
		if got := NatTypeName(k); got != want {
			t.Fatalf("NatTypeName(%d) = %q, want %q", k, got, want)
		}
	}
}

func TestUnmarshalV26AndV27NodeAndStats(t *testing.T) {
	// EasyTier v2.7.2 emits string enum names and quoted timestamps.
	var nodeV27 NodeInfo
	v27NodeJSON := `{
		"peer_id": 1538417951,
		"ipv4_addr": "10.126.126.4/24",
		"hostname": "nas-ds923",
		"stun_info": {
			"udp_nat_type": "PortRestricted",
			"tcp_nat_type": "FutureNatMode",
			"last_update_time": "1798160359",
			"public_ip": ["125.118.164.52"],
			"min_port": 53291,
			"max_port": 53291
		}
	}`
	if err := json.Unmarshal([]byte(v27NodeJSON), &nodeV27); err != nil {
		t.Fatalf("unmarshal v2.7 node failed: %v", err)
	}
	if nodeV27.StunInfo == nil || nodeV27.StunInfo.UDPNatType != 5 || nodeV27.StunInfo.UDPNatName != "PortRestricted" {
		t.Fatalf("unexpected v2.7 udp nat: %+v", nodeV27.StunInfo)
	}
	if nodeV27.StunInfo.TCPNatName != "FutureNatMode" || nodeV27.StunInfo.LastUpdateTime != 1798160359 {
		t.Fatalf("unexpected v2.7 tcp nat or timestamp: %+v", nodeV27.StunInfo)
	}

	// EasyTier v2.6.x emits integer enum codes and integer timestamps.
	var nodeV26 NodeInfo
	v26NodeJSON := `{"stun_info": {"udp_nat_type": 6, "tcp_nat_type": 3, "last_update_time": 1700000000}}`
	if err := json.Unmarshal([]byte(v26NodeJSON), &nodeV26); err != nil {
		t.Fatalf("unmarshal v2.6 node failed: %v", err)
	}
	if nodeV26.StunInfo.UDPNatName != "Symmetric" || nodeV26.StunInfo.TCPNatName != "FullCone" || nodeV26.StunInfo.LastUpdateTime != 1700000000 {
		t.Fatalf("unexpected v2.6 stun info: %+v", nodeV26.StunInfo)
	}

	// Stats accept numeric strings, null, and uint64 numbers.
	var stats []StatMetric
	statsJSON := `[
		{"name": "traffic_bytes_rx", "value": "6282", "labels": {"network_name": "scott-net"}},
		{"name": "peer_send_queue_full", "value": null, "labels": {}},
		{"name": "traffic_bytes_tx", "value": 360, "labels": {}}
	]`
	if err := json.Unmarshal([]byte(statsJSON), &stats); err != nil {
		t.Fatalf("unmarshal stats failed: %v", err)
	}
	if len(stats) != 3 || stats[0].Value != 6282 || stats[1].Value != 0 || stats[2].Value != 360 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
