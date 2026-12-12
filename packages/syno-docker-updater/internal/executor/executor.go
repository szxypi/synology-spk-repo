package executor

import (
	"context"

	"syno-docker-updater/internal/config"
)

type EnvStatus struct {
	Mode                string `json:"mode"` // direct_root | helper_connected | helper_disconnected
	UID                 int    `json:"uid"`
	DockerVersion       string `json:"docker_version,omitempty"`
	ComposeVersion      string `json:"compose_version,omitempty"`
	SynoWebAPIAvailable bool   `json:"syno_webapi_available"`
	HelperSocket        string `json:"helper_socket,omitempty"`
	Error               string `json:"error,omitempty"`
}

type ContainerInfo struct {
	ID                 string            `json:"id"`
	ShortID            string            `json:"short_id"`
	Name               string            `json:"name"`
	Image              string            `json:"image"`
	ImageID            string            `json:"image_id"`
	RepoDigests        []string          `json:"repo_digests,omitempty"`
	State              string            `json:"state"`       // running | exited | restarting | created | paused
	StatusText         string            `json:"status_text"` // e.g. "Up 5 hours"
	Health             string            `json:"health,omitempty"`
	Created            int64             `json:"created"`
	RestartCount       int               `json:"restart_count"`
	ComposeProject     string            `json:"compose_project,omitempty"`
	ComposeService     string            `json:"compose_service,omitempty"`
	ComposeWorkDir     string            `json:"compose_work_dir,omitempty"`
	ComposeConfigFiles string            `json:"compose_config_files,omitempty"`
	Ports              []string          `json:"ports,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
	IsPinnedTag        bool              `json:"is_pinned_tag"`
}

type DiskServiceInfo struct {
	ServiceName   string `json:"service_name"`
	ContainerName string `json:"container_name,omitempty"`
	Image         string `json:"image,omitempty"`
}

type ComposeProjectInfo struct {
	Key                string            `json:"key"` // compose:<name>
	Name               string            `json:"name"`
	WorkingDir         string            `json:"working_dir"`
	ConfigFiles        []string          `json:"config_files"`
	Containers         []ContainerInfo   `json:"containers"`
	DiskServices       []DiskServiceInfo `json:"disk_services,omitempty"`
	RunningCount       int               `json:"running_count"`
	TotalCount         int               `json:"total_count"`
	DiscoveredFromDisk bool              `json:"discovered_from_disk"`
}

type Inventory struct {
	Env                  EnvStatus            `json:"env"`
	ComposeProjects      []ComposeProjectInfo `json:"compose_projects"`
	StandaloneContainers []ContainerInfo      `json:"standalone_containers"`
}

type UpdateOptions struct {
	UseSynoStop       bool               `json:"use_syno_stop"`
	AutoRollback      bool               `json:"auto_rollback"`
	AutoPruneOldImage bool               `json:"auto_prune_old_image"`
	SkipPinnedTags    bool               `json:"skip_pinned_tags"`
	HealthWaitSeconds int                `json:"health_wait_seconds"`
	ExcludedServices  []string           `json:"excluded_services,omitempty"`
	ForcePull         bool               `json:"force_pull"`
	ProxyConfig       config.ProxyConfig `json:"proxy_config"`
	ComposeDirs       []string           `json:"compose_dirs,omitempty"`
}

type UpdateResult struct {
	Status       string                 `json:"status"` // updated | up_to_date | available | rolled_back | failed | skipped
	Summary      string                 `json:"summary"`
	Items        []config.HistoryDetail `json:"items"`
	Logs         []string               `json:"logs"`
	SynoStopUsed bool                   `json:"syno_stop_used"`
	RolledBack   bool                   `json:"rolled_back"`
	Error        string                 `json:"error,omitempty"`
}

type Executor interface {
	Ping(ctx context.Context) EnvStatus
	Discover(ctx context.Context, composeDirs []string, includeStopped bool) (*Inventory, error)
	CheckTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error)
	UpdateTarget(ctx context.Context, targetType, targetName string, opts UpdateOptions) (*UpdateResult, error)
	ContainerAction(ctx context.Context, containerName, action string, useSyno bool) error
	ContainerLogs(ctx context.Context, containerName string, tail int) (string, error)
	PruneImages(ctx context.Context) (string, error)
}
