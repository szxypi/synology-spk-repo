package synology

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const DefaultReverseProxyPath = "/usr/syno/etc/www/ReverseProxy.json"

type ReverseProxyRule struct {
	Description string `json:"description"`
	BackendHost string `json:"backend_host"`
	BackendPort int    `json:"backend_port"`
	FrontendURL string `json:"frontend_url"`
	FQDN        string `json:"fqdn"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
}

type rawRule struct {
	Description string `json:"description"`
	Backend     struct {
		FQDN     string `json:"fqdn"`
		Port     int    `json:"port"`
		Protocol int    `json:"protocol"`
	} `json:"backend"`
	Frontend struct {
		FQDN     string `json:"fqdn"`
		Port     int    `json:"port"`
		Protocol int    `json:"protocol"`
	} `json:"frontend"`
}

type ProxyIndex struct {
	ByPort map[int]ReverseProxyRule
	ByDesc map[string]ReverseProxyRule
}

// LoadReverseProxies reads Synology DSM's /usr/syno/etc/www/ReverseProxy.json (world-readable 0644).
// Returns an empty index without error if the file does not exist (e.g., non-DSM dev environment).
func LoadReverseProxies(path string) *ProxyIndex {
	idx := &ProxyIndex{
		ByPort: map[int]ReverseProxyRule{},
		ByDesc: map[string]ReverseProxyRule{},
	}
	if path == "" {
		path = DefaultReverseProxyPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return idx
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return idx
	}

	for k, v := range top {
		if k == "version" {
			continue
		}
		var rr rawRule
		if err := json.Unmarshal(v, &rr); err != nil {
			continue
		}
		fqdn := strings.TrimSpace(rr.Frontend.FQDN)
		if fqdn == "" || fqdn == "_" || rr.Frontend.Port <= 0 || rr.Backend.Port <= 0 {
			continue
		}
		if !isLocalBackend(rr.Backend.FQDN) {
			continue
		}

		proto := "http"
		if rr.Frontend.Protocol == 1 {
			proto = "https"
		}
		isDefaultPort := (proto == "http" && rr.Frontend.Port == 80) || (proto == "https" && rr.Frontend.Port == 443)
		url := fmt.Sprintf("%s://%s", proto, fqdn)
		if !isDefaultPort {
			url = fmt.Sprintf("%s://%s:%d", proto, fqdn, rr.Frontend.Port)
		}

		rule := ReverseProxyRule{
			Description: strings.TrimSpace(rr.Description),
			BackendHost: strings.TrimSpace(rr.Backend.FQDN),
			BackendPort: rr.Backend.Port,
			FrontendURL: url,
			FQDN:        fqdn,
			Port:        rr.Frontend.Port,
			Protocol:    proto,
		}

		// Prefer HTTPS rules when multiple rules point to the same backend port
		if prev, exists := idx.ByPort[rule.BackendPort]; !exists || (prev.Protocol != "https" && rule.Protocol == "https") {
			idx.ByPort[rule.BackendPort] = rule
		}
		if rule.Description != "" {
			norm := normalizeKey(rule.Description)
			if _, exists := idx.ByDesc[norm]; !exists {
				idx.ByDesc[norm] = rule
			}
		}
	}
	return idx
}

// Match finds a reverse proxy rule by backend port first, then by container/app name.
func (idx *ProxyIndex) Match(port int, containerName, appName string) (ReverseProxyRule, bool) {
	if idx == nil {
		return ReverseProxyRule{}, false
	}
	if port > 0 {
		if r, ok := idx.ByPort[port]; ok {
			return r, true
		}
	}
	for _, cand := range []string{containerName, appName} {
		n := normalizeKey(cand)
		if n == "" {
			continue
		}
		if r, ok := idx.ByDesc[n]; ok {
			return r, true
		}
	}
	return ReverseProxyRule{}, false
}

func isLocalBackend(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "" || h == "127.0.0.1" || h == "localhost" || h == "::1" || h == "0.0.0.0"
}

func normalizeKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}
