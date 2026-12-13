package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"syno-docker-portal/internal/docker"
)

type ProbeResult struct {
	Key       string `json:"key"`
	Reachable bool   `json:"reachable"`
	LatencyMs int64  `json:"latency_ms"`
}

type probeCache struct {
	mu      sync.Mutex
	expires time.Time
	results map[string]ProbeResult
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	if !force {
		s.probeCache.mu.Lock()
		if time.Now().Before(s.probeCache.expires) && s.probeCache.results != nil {
			cp := make(map[string]ProbeResult, len(s.probeCache.results))
			for k, v := range s.probeCache.results {
				cp[k] = v
			}
			s.probeCache.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"probes": cp, "cached": true})
			return
		}
		s.probeCache.mu.Unlock()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	snap := s.store.Snapshot()
	client := docker.NewClient(snap.Settings.DockerEndpoint)
	containers, err := client.ListContainers(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"probes": map[string]ProbeResult{}})
		return
	}

	type target struct {
		key  string
		port int
	}
	var targets []target
	for _, c := range containers {
		if c.State != "running" {
			continue
		}
		ov := snap.Overrides[c.Key]
		port := c.PrimaryPort
		if ov.Port > 0 {
			port = ov.Port
		}
		if port > 0 && !c.IsInfra {
			targets = append(targets, target{key: c.Key, port: port})
		}
	}

	results := make(map[string]ProbeResult, len(targets))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)

	for _, t := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(t target) {
			defer wg.Done()
			defer func() { <-sem }()
			start := time.Now()
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", t.port), 1200*time.Millisecond)
			elapsed := time.Since(start).Milliseconds()
			if elapsed == 0 {
				elapsed = 1
			}
			res := ProbeResult{Key: t.key, Reachable: err == nil, LatencyMs: elapsed}
			if conn != nil {
				_ = conn.Close()
			}
			mu.Lock()
			results[t.key] = res
			mu.Unlock()
		}(t)
	}
	wg.Wait()

	s.probeCache.mu.Lock()
	s.probeCache.results = results
	s.probeCache.expires = time.Now().Add(15 * time.Second)
	s.probeCache.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"probes": results, "cached": false})
}
