package easytier

import (
	"strings"
	"testing"
)

func TestMaskSecrets(t *testing.T) {
	in := `
[network_identity]
network_name = "demo-net"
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
	if !strings.Contains(out, `network_name = "demo-net"`) || !strings.Contains(out, `local_public_key = "pub-key-456"`) {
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
