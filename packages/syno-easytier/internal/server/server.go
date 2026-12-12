package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"syno-easytier/internal/config"
	"syno-easytier/internal/easytier"
	"syno-easytier/internal/monitor"
	"syno-easytier/internal/supervisor"
)

//go:embed ui/*
var uiFS embed.FS

const AppVersion = "1.0.0"

type Server struct {
	store  *config.Store
	sup    *supervisor.Supervisor
	mon    *monitor.Monitor
	client *easytier.Client
	mux    *http.ServeMux
}

func New(store *config.Store, sup *supervisor.Supervisor, mon *monitor.Monitor, client *easytier.Client) *Server {
	s := &Server{
		store:  store,
		sup:    sup,
		mon:    mon,
		client: client,
		mux:    http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/system", s.handleSystem)
	s.mux.HandleFunc("/api/settings", s.handleSettings)
	s.mux.HandleFunc("/api/instances", s.handleInstances)
	s.mux.HandleFunc("/api/instances/", s.handleInstanceSub)

	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("/", fileServer)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	return dec.Decode(dst)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"app":     "SynoEasyTier",
		"version": AppVersion,
		"time":    time.Now().UTC(),
	})
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ctx := r.Context()
	coreVer := s.client.CoreVersion(ctx)
	cliVer := s.client.CLIVersion(ctx)
	sys := easytier.InspectSystem(s.client.CoreBin, s.client.CLIBin, coreVer, cliVer)
	writeJSON(w, http.StatusOK, map[string]any{
		"app_version": AppVersion,
		"data_dir":    s.store.DataDir(),
		"system":      sys,
		"settings":    s.store.GetSettings(),
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.store.GetSettings())
	case http.MethodPut:
		var req config.Settings
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "无效 JSON: "+err.Error())
			return
		}
		cur := s.store.GetSettings()
		cur.PollIntervalSec = req.PollIntervalSec
		cur.HistorySize = req.HistorySize
		if err := s.store.SaveSettings(cur); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.store.GetSettings())
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

type InstanceListItem struct {
	Meta         config.InstanceMeta     `json:"meta"`
	Process      supervisor.ProcessState `json:"process"`
	RPCReachable bool                    `json:"rpc_reachable"`
	IPv4         string                  `json:"ipv4,omitempty"`
	Hostname     string                  `json:"hostname,omitempty"`
	Version      string                  `json:"version,omitempty"`
	PeerSummary  monitor.PeerSummary     `json:"peer_summary"`
	CurrentRates monitor.MetricPoint     `json:"current_rates"`
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListInstances()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]InstanceListItem, 0, len(list))
		for _, meta := range list {
			snap := s.mon.GetSnapshot(meta.ID)
			item := InstanceListItem{
				Meta:    meta,
				Process: s.sup.State(meta.ID),
			}
			if snap != nil {
				item.RPCReachable = snap.RPCReachable
				item.PeerSummary = snap.PeerSummary
				item.CurrentRates = snap.CurrentRates
				if snap.Node != nil {
					item.IPv4 = snap.Node.IPv4Addr
					item.Hostname = snap.Node.Hostname
					item.Version = snap.Node.Version
				}
			}
			out = append(out, item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"instances": out})

	case http.MethodPost:
		var req struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			AutoStart   bool   `json:"auto_start"`
			RPCPortal   string `json:"rpc_portal"`
			ConfigTOML  string `json:"config_toml"`
			StartNow    bool   `json:"start_now"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "无效请求: "+err.Error())
			return
		}
		if strings.TrimSpace(req.ConfigTOML) != "" {
			normalized := config.NormalizeLineEndings(req.ConfigTOML)
			if err := s.client.CheckConfig(r.Context(), normalized); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			req.ConfigTOML = normalized
		}
		if strings.TrimSpace(req.Name) == "" {
			if parsed := config.ParseInstanceName(req.ConfigTOML); parsed != "" {
				req.Name = parsed
			} else {
				req.Name = "EasyTier 实例"
			}
		}
		meta, err := s.store.CreateInstance(config.InstanceMeta{
			ID:          strings.TrimSpace(req.ID),
			Name:        strings.TrimSpace(req.Name),
			Description: strings.TrimSpace(req.Description),
			AutoStart:   req.AutoStart,
			RPCPortal:   strings.TrimSpace(req.RPCPortal),
		}, req.ConfigTOML)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		var startErr string
		if req.StartNow {
			if err := s.sup.Start(meta.ID); err != nil {
				startErr = err.Error()
			} else {
				go s.mon.PollOne(meta)
			}
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"meta":        meta,
			"start_error": startErr,
		})

	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleInstanceSub(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/instances/")
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, http.StatusNotFound, "missing instance id")
		return
	}
	id := parts[0]
	if err := config.ValidateInstanceID(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if len(parts) == 1 {
		s.handleInstanceDetail(w, r, id)
		return
	}

	action := parts[1]
	switch action {
	case "config":
		if len(parts) == 3 && parts[2] == "check" {
			s.handleCheckConfig(w, r)
			return
		}
		s.handleInstanceConfig(w, r, id)
	case "backups":
		if len(parts) == 3 {
			s.handleReadBackup(w, r, id, parts[2])
			return
		}
		writeErr(w, http.StatusNotFound, "not found")
	case "start":
		s.handleLifecycle(w, r, id, "start")
	case "stop":
		s.handleLifecycle(w, r, id, "stop")
	case "restart":
		s.handleLifecycle(w, r, id, "restart")
	case "poll":
		s.handleForcePoll(w, r, id)
	case "extras":
		s.handleExtras(w, r, id)
	case "prometheus":
		s.handlePrometheus(w, r, id)
	case "stun":
		s.handleStun(w, r, id)
	case "connector":
		s.handleConnector(w, r, id)
	case "mapped-listener":
		s.handleMappedListener(w, r, id)
	case "port-forward":
		s.handlePortForward(w, r, id)
	case "whitelist":
		s.handleWhitelist(w, r, id)
	case "logger":
		s.handleLogger(w, r, id)
	case "logs":
		s.handleLogs(w, r, id)
	default:
		writeErr(w, http.StatusNotFound, "unknown endpoint")
	}
}

func (s *Server) handleInstanceDetail(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		meta, err := s.store.GetInstance(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "实例不存在")
			return
		}
		snap := s.mon.GetSnapshot(id)
		writeJSON(w, http.StatusOK, map[string]any{
			"meta":     meta,
			"snapshot": snap,
		})

	case http.MethodPut:
		var req struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
			AutoStart   *bool   `json:"auto_start"`
			ConfigTOML  *string `json:"config_toml"`
			Restart     bool    `json:"restart"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "无效请求: "+err.Error())
			return
		}
		if req.ConfigTOML != nil {
			normalized := config.NormalizeLineEndings(*req.ConfigTOML)
			if err := s.client.CheckConfig(r.Context(), normalized); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			req.ConfigTOML = &normalized
		}
		meta, err := s.store.UpdateInstance(id, req.Name, req.Description, req.AutoStart, req.ConfigTOML)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		var restartErr string
		if req.Restart {
			if err := s.sup.Restart(id); err != nil {
				restartErr = err.Error()
			} else {
				time.Sleep(400 * time.Millisecond)
				s.mon.PollOne(meta)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"meta":          meta,
			"restart_error": restartErr,
		})

	case http.MethodDelete:
		_ = s.sup.Remove(id)
		s.mon.DeleteInstance(id)
		if err := s.store.DeleteInstance(id); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": id})

	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleInstanceConfig(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.store.GetInstance(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "实例不存在")
		return
	}
	raw, err := s.store.ReadInstanceTOML(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	backups, _ := s.store.ListBackups(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"meta":        meta,
		"config_toml": raw,
		"backups":     backups,
		"log_dir":     s.store.InstanceLogDir(id),
	})
}

func (s *Server) handleCheckConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		ConfigTOML string `json:"config_toml"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效请求: "+err.Error())
		return
	}
	normalized := config.NormalizeLineEndings(req.ConfigTOML)
	if err := s.client.CheckConfig(r.Context(), normalized); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":      true,
		"rpc_portal": config.ParseRPCPortal(normalized),
	})
}

func (s *Server) handleReadBackup(w http.ResponseWriter, r *http.Request, id, name string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	txt, err := s.store.ReadBackup(id, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        name,
		"config_toml": txt,
	})
}

func (s *Server) handleLifecycle(w http.ResponseWriter, r *http.Request, id, op string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.store.GetInstance(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "实例不存在")
		return
	}
	switch op {
	case "start":
		err = s.sup.Start(id)
	case "stop":
		err = s.sup.Stop(id)
	case "restart":
		err = s.sup.Restart(id)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if op != "stop" {
		time.Sleep(400 * time.Millisecond)
	}
	snap := s.mon.PollOne(meta)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"snapshot": snap,
	})
}

func (s *Server) handleForcePoll(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.store.GetInstance(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "实例不存在")
		return
	}
	snap := s.mon.PollOne(meta)
	writeJSON(w, http.StatusOK, map[string]any{"snapshot": snap})
}

func (s *Server) requireRunningMeta(id string) (config.InstanceMeta, error) {
	meta, err := s.store.GetInstance(id)
	if err != nil {
		return meta, errors.New("实例不存在")
	}
	st := s.sup.State(id)
	if !st.Running {
		return meta, errors.New("实例未运行，无法执行 RPC 操作")
	}
	return meta, nil
}

func (s *Server) handleExtras(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	extras := s.mon.FetchRuntimeExtras(r.Context(), meta.RPCPortal)
	writeJSON(w, http.StatusOK, extras)
}

func (s *Server) handlePrometheus(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	txt, err := s.client.GetPrometheus(r.Context(), meta.RPCPortal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(txt))
}

func (s *Server) handleStun(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 22*time.Second)
	defer cancel()
	out, err := s.client.RunStunTest(ctx, meta.RPCPortal)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"output": out})
}

func (s *Server) handleConnector(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Action string `json:"action"`
		URI    string `json:"uri"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.URI) == "" {
		writeErr(w, http.StatusBadRequest, "请提供有效的连接器 URI（如 tcp://1.2.3.4:11010）")
		return
	}
	var out string
	switch req.Action {
	case "add":
		out, err = s.client.AddConnector(r.Context(), meta.RPCPortal, strings.TrimSpace(req.URI))
	case "remove":
		out, err = s.client.RemoveConnector(r.Context(), meta.RPCPortal, strings.TrimSpace(req.URI))
	default:
		writeErr(w, http.StatusBadRequest, "action 仅支持 add 或 remove")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleMappedListener(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Action string `json:"action"`
		URI    string `json:"uri"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.URI) == "" {
		writeErr(w, http.StatusBadRequest, "请提供有效的映射监听 URI")
		return
	}
	var out string
	switch req.Action {
	case "add":
		out, err = s.client.AddMappedListener(r.Context(), meta.RPCPortal, strings.TrimSpace(req.URI))
	case "remove":
		out, err = s.client.RemoveMappedListener(r.Context(), meta.RPCPortal, strings.TrimSpace(req.URI))
	default:
		writeErr(w, http.StatusBadRequest, "action 仅支持 add 或 remove")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handlePortForward(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Action   string `json:"action"`
		Proto    string `json:"proto"`
		BindAddr string `json:"bind_addr"`
		DstAddr  string `json:"dst_addr"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效参数")
		return
	}
	req.Proto = strings.ToLower(strings.TrimSpace(req.Proto))
	if req.Proto != "tcp" && req.Proto != "udp" {
		writeErr(w, http.StatusBadRequest, "协议仅支持 tcp 或 udp")
		return
	}
	if strings.TrimSpace(req.BindAddr) == "" || strings.TrimSpace(req.DstAddr) == "" {
		writeErr(w, http.StatusBadRequest, "请填写绑定地址与目标地址")
		return
	}
	var out string
	switch req.Action {
	case "add":
		out, err = s.client.AddPortForward(r.Context(), meta.RPCPortal, req.Proto, strings.TrimSpace(req.BindAddr), strings.TrimSpace(req.DstAddr))
	case "remove":
		out, err = s.client.RemovePortForward(r.Context(), meta.RPCPortal, req.Proto, strings.TrimSpace(req.BindAddr), strings.TrimSpace(req.DstAddr))
	default:
		writeErr(w, http.StatusBadRequest, "action 仅支持 add 或 remove")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleWhitelist(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Proto string   `json:"proto"`
		Ports []string `json:"ports"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效参数")
		return
	}
	clean := make([]string, 0, len(req.Ports))
	for _, p := range req.Ports {
		p = strings.TrimSpace(p)
		if p != "" {
			clean = append(clean, p)
		}
	}
	out, err := s.client.SetWhitelist(r.Context(), meta.RPCPortal, req.Proto, clean)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleLogger(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, err := s.requireRunningMeta(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Level string `json:"level"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效参数")
		return
	}
	level := strings.ToLower(strings.TrimSpace(req.Level))
	switch level {
	case "off", "error", "warn", "info", "debug", "trace":
	default:
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("不支持的日志级别: %s", level))
		return
	}
	out, err := s.client.SetLoggerLevel(r.Context(), meta.RPCPortal, level)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if _, err := s.store.GetInstance(id); err != nil {
		writeErr(w, http.StatusNotFound, "实例不存在")
		return
	}
	fileName := r.URL.Query().Get("file")
	lines := 200
	if q := r.URL.Query().Get("lines"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			lines = n
		}
	}
	files := s.sup.ListLogFiles(id)
	activeFile, content, err := s.sup.ReadLogTail(id, fileName, lines)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files":       files,
		"active_file": activeFile,
		"content":     content,
	})
}
