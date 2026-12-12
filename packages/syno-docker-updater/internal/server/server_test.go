package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syno-docker-updater/internal/config"
	"syno-docker-updater/internal/executor"
	"syno-docker-updater/internal/scheduler"
)

type mockExec struct{}

func (m *mockExec) Ping(ctx context.Context) executor.EnvStatus {
	return executor.EnvStatus{Mode: "direct_root", DockerVersion: "24.0.2", ComposeVersion: "2.20.2", SynoWebAPIAvailable: true}
}
func (m *mockExec) Discover(ctx context.Context, dirs []string, inc bool) (*executor.Inventory, error) {
	return &executor.Inventory{
		Env: m.Ping(ctx),
		ComposeProjects: []executor.ComposeProjectInfo{
			{
				Key:          "compose:subconverter-extended",
				Name:         "subconverter-extended",
				WorkingDir:   "/volume3/docker/subConverter-extended",
				RunningCount: 1,
				TotalCount:   1,
				Containers: []executor.ContainerInfo{
					{Name: "SubConverter-Extended", Image: "ghcr.io/aethersailor/subconverter-extended:latest", State: "running", ComposeProject: "subconverter-extended", ComposeService: "subconverter-extended"},
				},
			},
		},
		StandaloneContainers: []executor.ContainerInfo{
			{Name: "vaultwarden", Image: "vaultwarden/server:latest", State: "running"},
		},
	}, nil
}
func (m *mockExec) CheckTarget(ctx context.Context, tt, tn string, opts executor.UpdateOptions) (*executor.UpdateResult, error) {
	return &executor.UpdateResult{Status: "up_to_date", Summary: "ok"}, nil
}
func (m *mockExec) UpdateTarget(ctx context.Context, tt, tn string, opts executor.UpdateOptions) (*executor.UpdateResult, error) {
	return &executor.UpdateResult{Status: "updated", Summary: "ok", SynoStopUsed: true}, nil
}
func (m *mockExec) ContainerAction(ctx context.Context, name, action string, useSyno bool) error { return nil }
func (m *mockExec) ContainerLogs(ctx context.Context, name string, tail int) (string, error)     { return "hello log", nil }
func (m *mockExec) PruneImages(ctx context.Context) (string, error)                              { return "Total reclaimed space: 0B", nil }

func TestServerOverviewGroupsAndPolicies(t *testing.T) {
	st, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	me := &mockExec{}
	sc := scheduler.New(st, me)
	srv := New(st, me, sc)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Embedded UI serves index.html
	resp, err := http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET / failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// 2. Create custom group
	grpBody := `{"name":"核心代理","color":"#2563eb","policy":{"enabled":true,"mode":"update","frequency":"weekly","time_of_day":"04:00","weekdays":[0]},"members":["compose:subconverter-extended"]}`
	resp, err = http.Post(ts.URL+"/api/groups", "application/json", bytes.NewBufferString(grpBody))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /api/groups failed: err=%v status=%d", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 3. Overview reflects effective policy & NextRunAt
	resp, err = http.Get(ts.URL + "/api/overview")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/overview failed: err=%v", err)
	}
	defer resp.Body.Close()
	var ov struct {
		EffectivePolicies map[string]config.EffectivePolicy `json:"effective_policies"`
		Stats             map[string]int                    `json:"stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if ov.Stats["compose_count"] != 1 || ov.Stats["standalone_count"] != 1 || ov.Stats["group_count"] != 1 {
		t.Fatalf("unexpected stats: %+v", ov.Stats)
	}
	eff := ov.EffectivePolicies["compose:subconverter-extended"]
	if eff.Source != "group:核心代理" || eff.NextRunAt == nil {
		t.Fatalf("unexpected effective policy: %+v", eff)
	}
}
