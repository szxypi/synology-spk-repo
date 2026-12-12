package registry

import (
	"testing"

	"syno-docker-updater/internal/config"
)

func TestParseImageRef(t *testing.T) {
	cases := []struct {
		in       string
		reg      string
		apiHost  string
		repo     string
		tag      string
	}{
		{"postgres:14", "docker.io", "registry-1.docker.io", "library/postgres", "14"},
		{"nginx", "docker.io", "registry-1.docker.io", "library/nginx", "latest"},
		{"irinesistiana/mosdns:latest", "docker.io", "registry-1.docker.io", "irinesistiana/mosdns", "latest"},
		{"ghcr.io/aethersailor/subconverter-extended:latest", "ghcr.io", "ghcr.io", "aethersailor/subconverter-extended", "latest"},
		{"registry.cn-hangzhou.aliyuncs.com/mtphotos/mt-photos:latest", "registry.cn-hangzhou.aliyuncs.com", "registry.cn-hangzhou.aliyuncs.com", "mtphotos/mt-photos", "latest"},
	}
	for _, tc := range cases {
		got := ParseImageRef(tc.in)
		if got.Registry != tc.reg || got.APIHost != tc.apiHost || got.Repository != tc.repo || got.Tag != tc.tag {
			t.Errorf("ParseImageRef(%q) = %+v, want reg=%s api=%s repo=%s tag=%s", tc.in, got, tc.reg, tc.apiHost, tc.repo, tc.tag)
		}
	}
}

func TestIsPinnedTag(t *testing.T) {
	pinned := []string{"14", "16-alpine", "v1.55.0", "1.1.16", "5.7", "3.20", "2026-12-01"}
	for _, tag := range pinned {
		if !IsPinnedTag(tag) {
			t.Errorf("expected %q to be detected as pinned", tag)
		}
	}
	rolling := []string{"latest", "release", "stable", "onnx-latest", "alpine", "main"}
	for _, tag := range rolling {
		if IsPinnedTag(tag) {
			t.Errorf("expected %q NOT to be pinned", tag)
		}
	}
}

func TestMatchProxy(t *testing.T) {
	cfg := config.ProxyConfig{
		DefaultProxy: "",
		Rules: []config.ProxyRule{
			{RegistryPattern: "ghcr.io", ProxyURL: "DIRECT", Enabled: true},
			{RegistryPattern: "*.aliyuncs.com", ProxyURL: "DIRECT", Enabled: true},
			{RegistryPattern: "docker.io", ProxyURL: "http://192.168.50.240:6152", Enabled: true},
		},
	}
	if got := MatchProxy(cfg, "docker.io"); got != "http://192.168.50.240:6152" {
		t.Fatalf("docker.io proxy = %q", got)
	}
	if got := MatchProxy(cfg, "ghcr.io"); got != "" {
		t.Fatalf("ghcr.io proxy = %q, want direct", got)
	}
	if got := MatchProxy(cfg, "registry.cn-hangzhou.aliyuncs.com"); got != "" {
		t.Fatalf("aliyun proxy = %q, want direct", got)
	}
}
