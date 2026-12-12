package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"
)

// HelperServer runs as root on a local Unix socket and exposes ONLY a strict set of typed RPC calls
// to the unprivileged DSM 7 SPK package process.
type HelperServer struct {
	SocketPath string
	SocketGroup string
	Direct     *DirectExecutor
}

func (s *HelperServer) ListenAndServe(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.SocketPath), 0o755); err != nil {
		return fmt.Errorf("create socket dir: %w", err)
	}
	_ = os.Remove(s.SocketPath)

	ln, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", s.SocketPath, err)
	}
	defer ln.Close()

	// Allow owner (root) and package group to connect
	perm := os.FileMode(0o660)
	if s.SocketGroup != "" {
		if grp, err := user.LookupGroup(s.SocketGroup); err == nil {
			if gid, err := strconv.Atoi(grp.Gid); err == nil {
				_ = os.Chown(s.SocketPath, 0, gid)
			}
		}
	} else {
		perm = 0o666
	}
	if err := os.Chmod(s.SocketPath, perm); err != nil {
		return fmt.Errorf("chmod unix socket: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/rpc/ping", func(w http.ResponseWriter, r *http.Request) {
		writeRPCJSON(w, s.Direct.Ping(r.Context()))
	})
	mux.HandleFunc("/rpc/discover", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ComposeDirs    []string `json:"compose_dirs"`
			IncludeStopped bool     `json:"include_stopped"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, 400, err)
			return
		}
		inv, err := s.Direct.Discover(r.Context(), req.ComposeDirs, req.IncludeStopped)
		if err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, inv)
	})
	mux.HandleFunc("/rpc/check", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetType string        `json:"target_type"`
			TargetName string        `json:"target_name"`
			Options    UpdateOptions `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, 400, err)
			return
		}
		res, err := s.Direct.CheckTarget(r.Context(), req.TargetType, req.TargetName, req.Options)
		if err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, res)
	})
	mux.HandleFunc("/rpc/update", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetType string        `json:"target_type"`
			TargetName string        `json:"target_name"`
			Options    UpdateOptions `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, 400, err)
			return
		}
		res, err := s.Direct.UpdateTarget(r.Context(), req.TargetType, req.TargetName, req.Options)
		if err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, res)
	})
	mux.HandleFunc("/rpc/action", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ContainerName string `json:"container_name"`
			Action        string `json:"action"`
			UseSyno       bool   `json:"use_syno"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, 400, err)
			return
		}
		if err := s.Direct.ContainerAction(r.Context(), req.ContainerName, req.Action, req.UseSyno); err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/rpc/logs", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ContainerName string `json:"container_name"`
			Tail          int    `json:"tail"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeRPCError(w, 400, err)
			return
		}
		logs, err := s.Direct.ContainerLogs(r.Context(), req.ContainerName, req.Tail)
		if err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, map[string]string{"logs": logs})
	})
	mux.HandleFunc("/rpc/prune", func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Direct.PruneImages(r.Context())
		if err != nil {
			writeRPCError(w, 500, err)
			return
		}
		writeRPCJSON(w, map[string]string{"output": out})
	})

	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	err = srv.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func writeRPCJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeRPCError(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// HelperClient implements Executor by forwarding requests over the root helper Unix socket.
type HelperClient struct {
	SocketPath string
	hc         *http.Client
}

func NewHelperClient(socketPath string) *HelperClient {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &HelperClient{
		SocketPath: socketPath,
		hc:         &http.Client{Transport: tr, Timeout: 20 * time.Minute},
	}
}

func (c *HelperClient) call(ctx context.Context, path string, reqBody any, respOut any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper"+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 Root Helper (%s): %w", c.SocketPath, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var er struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &er) == nil && er.Error != "" {
			return fmt.Errorf("%s", er.Error)
		}
		return fmt.Errorf("helper HTTP %d: %s", resp.StatusCode, string(raw))
	}
	if respOut != nil {
		return json.Unmarshal(raw, respOut)
	}
	return nil
}

func (c *HelperClient) Ping(ctx context.Context) EnvStatus {
	var st EnvStatus
	if err := c.call(ctx, "/rpc/ping", nil, &st); err != nil {
		return EnvStatus{
			Mode:         "helper_disconnected",
			UID:          os.Getuid(),
			HelperSocket: c.SocketPath,
			Error:        err.Error(),
		}
	}
	st.Mode = "helper_connected"
	st.HelperSocket = c.SocketPath
	return st
}

func (c *HelperClient) Discover(ctx context.Context, composeDirs []string, includeStopped bool) (*Inventory, error) {
	var inv Inventory
	err := c.call(ctx, "/rpc/discover", map[string]any{
		"compose_dirs":    composeDirs,
		"include_stopped": includeStopped,
	}, &inv)
	if err != nil {
		return nil, err
	}
	inv.Env.Mode = "helper_connected"
	inv.Env.HelperSocket = c.SocketPath
	return &inv, nil
}

func (c *HelperClient) CheckTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error) {
	var res UpdateResult
	err := c.call(ctx, "/rpc/check", map[string]any{
		"target_type": targetType,
		"target_name": targetName,
		"options":     opts,
	}, &res)
	return &res, err
}

func (c *HelperClient) UpdateTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error) {
	var res UpdateResult
	err := c.call(ctx, "/rpc/update", map[string]any{
		"target_type": targetType,
		"target_name": targetName,
		"options":     opts,
	}, &res)
	return &res, err
}

func (c *HelperClient) ContainerAction(ctx context.Context, containerName, action string, useSyno bool) error {
	return c.call(ctx, "/rpc/action", map[string]any{
		"container_name": containerName,
		"action":         action,
		"use_syno":       useSyno,
	}, nil)
}

func (c *HelperClient) ContainerLogs(ctx context.Context, containerName string, tail int) (string, error) {
	var out struct {
		Logs string `json:"logs"`
	}
	err := c.call(ctx, "/rpc/logs", map[string]any{
		"container_name": containerName,
		"tail":           tail,
	}, &out)
	return out.Logs, err
}

func (c *HelperClient) PruneImages(ctx context.Context) (string, error) {
	var out struct {
		Output string `json:"output"`
	}
	err := c.call(ctx, "/rpc/prune", nil, &out)
	return out.Output, err
}
