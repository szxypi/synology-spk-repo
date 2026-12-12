package monitor

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"syno-easytier/internal/config"
	"syno-easytier/internal/easytier"
	"syno-easytier/internal/supervisor"
)

// MetricPoint is one time-series sample for dashboard sparklines & throughput charts.
type MetricPoint struct {
	Timestamp     int64   `json:"ts"`
	RxBps         float64 `json:"rx_bps"`
	TxBps         float64 `json:"tx_bps"`
	ForwardedBps  float64 `json:"fwd_bps"`
	RxBytesTotal  uint64  `json:"rx_bytes_total"`
	TxBytesTotal  uint64  `json:"tx_bytes_total"`
	FwdBytesTotal uint64  `json:"fwd_bytes_total"`
	PeerCount     int     `json:"peer_count"`
	P2PCount      int     `json:"p2p_count"`
	RelayCount    int     `json:"relay_count"`
	RSSBytes      uint64  `json:"rss_bytes"`
}

// InstanceSnapshot holds the latest collected live telemetry for one instance.
type InstanceSnapshot struct {
	InstanceID   string                  `json:"instance_id"`
	CollectedAt  time.Time               `json:"collected_at"`
	RPCReachable bool                    `json:"rpc_reachable"`
	RPCError     string                  `json:"rpc_error,omitempty"`
	Process      supervisor.ProcessState `json:"process"`
	Node         *easytier.NodeInfo      `json:"node,omitempty"`
	Peers        []easytier.PeerRow      `json:"peers"`
	Routes       []easytier.RouteRow     `json:"routes"`
	Stats        map[string]uint64       `json:"stats"`
	CurrentRates MetricPoint             `json:"current_rates"`
	History      []MetricPoint           `json:"history"`
	PeerSummary  PeerSummary             `json:"peer_summary"`
}

type PeerSummary struct {
	Total       int `json:"total"`
	RemoteTotal int `json:"remote_total"`
	P2P         int `json:"p2p"`
	Relay       int `json:"relay"`
}

type prevSample struct {
	at        time.Time
	rxBytes   uint64
	txBytes   uint64
	fwdBytes  uint64
	hasSample bool
}

// Monitor periodically polls all running EasyTier instances via RPC and records history.
type Monitor struct {
	mu      sync.RWMutex
	store   *config.Store
	sup     *supervisor.Supervisor
	client  *easytier.Client
	snaps   map[string]*InstanceSnapshot
	history map[string][]MetricPoint
	prev    map[string]prevSample
	ctx     context.Context
	cancel  context.CancelFunc
}

func New(store *config.Store, sup *supervisor.Supervisor, client *easytier.Client) *Monitor {
	ctx, cancel := context.WithCancel(context.Background())
	return &Monitor{
		store:   store,
		sup:     sup,
		client:  client,
		snaps:   make(map[string]*InstanceSnapshot),
		history: make(map[string][]MetricPoint),
		prev:    make(map[string]prevSample),
		ctx:     ctx,
		cancel:  cancel,
	}
}

func (m *Monitor) Start() {
	go m.loop()
}

func (m *Monitor) Stop() {
	m.cancel()
}

func (m *Monitor) loop() {
	m.PollAll()
	for {
		interval := time.Duration(m.store.GetSettings().PollIntervalSec) * time.Second
		if interval < 2*time.Second {
			interval = 5 * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			m.PollAll()
		}
	}
}

func (m *Monitor) PollAll() {
	instances, err := m.store.ListInstances()
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for _, inst := range instances {
		wg.Add(1)
		go func(meta config.InstanceMeta) {
			defer wg.Done()
			m.PollOne(meta)
		}(inst)
	}
	wg.Wait()
}

func (m *Monitor) PollOne(meta config.InstanceMeta) *InstanceSnapshot {
	proc := m.sup.State(meta.ID)
	now := time.Now().UTC()

	snap := &InstanceSnapshot{
		InstanceID:  meta.ID,
		CollectedAt: now,
		Process:     proc,
		Peers:       []easytier.PeerRow{},
		Routes:      []easytier.RouteRow{},
		Stats:       map[string]uint64{},
	}

	// Even if not started by our supervisor, try RPC if portal responds? Only when running to avoid stale external port confusion;
	// actually checking when proc.Running keeps status authoritative.
	if proc.Running {
		rpc := meta.RPCPortal
		node, nodeErr := m.client.GetNode(m.ctx, rpc)
		if nodeErr != nil {
			snap.RPCReachable = false
			snap.RPCError = nodeErr.Error()
		} else {
			snap.RPCReachable = true
			snap.Node = node
			if peers, err := m.client.GetPeers(m.ctx, rpc); err == nil {
				snap.Peers = peers
			}
			if routes, err := m.client.GetRoutes(m.ctx, rpc); err == nil {
				snap.Routes = routes
			}
			if stats, err := m.client.GetStats(m.ctx, rpc); err == nil {
				for _, s := range stats {
					snap.Stats[s.Name] += s.Value
				}
			}
		}
	}

	// Summarize peers
	var ps PeerSummary
	ps.Total = len(snap.Peers)
	for _, peer := range snap.Peers {
		costLower := strings.ToLower(strings.TrimSpace(peer.Cost))
		if costLower == "local" {
			continue
		}
		ps.RemoteTotal++
		if costLower == "p2p" {
			ps.P2P++
		} else if strings.HasPrefix(costLower, "relay") {
			ps.Relay++
		}
	}
	snap.PeerSummary = ps

	// Compute throughput deltas
	rxTotal := snap.Stats["traffic_bytes_rx"]
	txTotal := snap.Stats["traffic_bytes_tx"]
	fwdTotal := snap.Stats["traffic_bytes_forwarded"]

	point := MetricPoint{
		Timestamp:     now.Unix(),
		RxBytesTotal:  rxTotal,
		TxBytesTotal:  txTotal,
		FwdBytesTotal: fwdTotal,
		PeerCount:     ps.RemoteTotal,
		P2PCount:      ps.P2P,
		RelayCount:    ps.Relay,
		RSSBytes:      proc.Usage.RSSBytes,
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if snap.RPCReachable {
		prev := m.prev[meta.ID]
		if prev.hasSample {
			dt := now.Sub(prev.at).Seconds()
			if dt > 0.2 {
				if rxTotal >= prev.rxBytes {
					point.RxBps = float64(rxTotal-prev.rxBytes) / dt
				}
				if txTotal >= prev.txBytes {
					point.TxBps = float64(txTotal-prev.txBytes) / dt
				}
				if fwdTotal >= prev.fwdBytes {
					point.ForwardedBps = float64(fwdTotal-prev.fwdBytes) / dt
				}
			}
		}
		m.prev[meta.ID] = prevSample{
			at:        now,
			rxBytes:   rxTotal,
			txBytes:   txTotal,
			fwdBytes:  fwdTotal,
			hasSample: true,
		}
	} else {
		delete(m.prev, meta.ID)
	}

	maxHist := m.store.GetSettings().HistorySize
	if maxHist < 30 {
		maxHist = 180
	}
	hist := append(m.history[meta.ID], point)
	if len(hist) > maxHist {
		hist = hist[len(hist)-maxHist:]
	}
	m.history[meta.ID] = hist

	snap.CurrentRates = point
	snap.History = append([]MetricPoint(nil), hist...)
	m.snaps[meta.ID] = snap
	return snap
}

func (m *Monitor) GetSnapshot(id string) *InstanceSnapshot {
	m.mu.RLock()
	snap, ok := m.snaps[id]
	m.mu.RUnlock()
	if ok && snap != nil {
		// Refresh live process state so start/stop reflects immediately
		cp := *snap
		cp.Process = m.sup.State(id)
		return &cp
	}
	meta, err := m.store.GetInstance(id)
	if err != nil {
		return nil
	}
	return m.PollOne(meta)
}

func (m *Monitor) DeleteInstance(id string) {
	m.mu.Lock()
	delete(m.snaps, id)
	delete(m.history, id)
	delete(m.prev, id)
	m.mu.Unlock()
}

// RuntimeExtras fetches on-demand extra RPC views (connectors, mapped-listeners, peer-center, proxy, vpn-portal, port-forward, acl, whitelist, logger).
type RuntimeExtras struct {
	Connectors      json.RawMessage `json:"connectors"`
	MappedListeners json.RawMessage `json:"mapped_listeners"`
	PeerCenter      json.RawMessage `json:"peer_center"`
	Proxy           json.RawMessage `json:"proxy"`
	VPNPortal       json.RawMessage `json:"vpn_portal"`
	PortForwards    json.RawMessage `json:"port_forwards"`
	ACL             json.RawMessage `json:"acl"`
	Whitelist       json.RawMessage `json:"whitelist"`
	Logger          json.RawMessage `json:"logger"`
}

func (m *Monitor) FetchRuntimeExtras(ctx context.Context, rpcPortal string) RuntimeExtras {
	var out RuntimeExtras
	type task struct {
		dst  *json.RawMessage
		args []string
	}
	tasks := []task{
		{&out.Connectors, []string{"connector"}},
		{&out.MappedListeners, []string{"mapped-listener"}},
		{&out.PeerCenter, []string{"peer-center"}},
		{&out.Proxy, []string{"proxy"}},
		{&out.VPNPortal, []string{"vpn-portal"}},
		{&out.PortForwards, []string{"port-forward"}},
		{&out.ACL, []string{"acl"}},
		{&out.Whitelist, []string{"whitelist", "show"}},
		{&out.Logger, []string{"logger", "get"}},
	}
	var wg sync.WaitGroup
	for _, t := range tasks {
		wg.Add(1)
		go func(tk task) {
			defer wg.Done()
			raw, err := m.client.GetJSONRaw(ctx, rpcPortal, tk.args...)
			if err != nil {
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				*tk.dst = b
				return
			}
			*tk.dst = raw
		}(t)
	}
	wg.Wait()
	return out
}
