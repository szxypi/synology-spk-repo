package config

import "time"

// AppConfig holds the complete persistent configuration for SynoDockerUpdater.
type AppConfig struct {
	Version               int                      `json:"version"`
	Timezone              string                   `json:"timezone"`
	Auth                  AuthConfig               `json:"auth"`
	Scan                  ScanConfig               `json:"scan"`
	UpdateDefaults        UpdateDefaults           `json:"update_defaults"`
	Proxy                 ProxyConfig              `json:"proxy"`
	Notifications         []NotifyChannel          `json:"notifications"`
	Groups                []CustomGroup            `json:"groups"`
	Targets               map[string]*TargetConfig `json:"targets"`
	GlobalComposePolicy   SchedulePolicy           `json:"global_compose_policy"`
	GlobalContainerPolicy SchedulePolicy           `json:"global_container_policy"`
}

type AuthConfig struct {
	Enabled      bool   `json:"enabled"`
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash,omitempty"`
}

type ScanConfig struct {
	ComposeDirs    []string `json:"compose_dirs"`
	IncludeStopped bool     `json:"include_stopped"`
}

type UpdateDefaults struct {
	UseSynoStop       bool `json:"use_syno_stop"`
	HealthWaitSeconds int  `json:"health_wait_seconds"`
	AutoRollback      bool `json:"auto_rollback"`
	AutoPruneOldImage bool `json:"auto_prune_old_image"`
	SkipPinnedTags    bool `json:"skip_pinned_tags"`
}

type ProxyConfig struct {
	DefaultProxy string      `json:"default_proxy"`
	Rules        []ProxyRule `json:"rules"`
}

// ProxyRule matches a registry host pattern (e.g. "docker.io", "ghcr.io", "*.aliyuncs.com").
// ProxyURL empty or "DIRECT" means direct connection.
type ProxyRule struct {
	ID              string `json:"id"`
	RegistryPattern string `json:"registry_pattern"`
	ProxyURL        string `json:"proxy_url"`
	Enabled         bool   `json:"enabled"`
	Note            string `json:"note"`
}

type NotifyChannel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"` // webhook | bark | telegram | wecom | dingtalk
	Enabled bool     `json:"enabled"`
	URL     string   `json:"url"`
	Token   string   `json:"token,omitempty"`
	ChatID  string   `json:"chat_id,omitempty"`
	Secret  string   `json:"secret,omitempty"`
	Events  []string `json:"events"` // updated | failed | rolled_back | available
}

type CustomGroup struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Color       string         `json:"color"`
	Policy      SchedulePolicy `json:"policy"`
	Members     []string       `json:"members"` // target keys: compose:<name> or container:<name>
}

type TargetConfig struct {
	Key              string          `json:"key"` // compose:<name> or container:<name>
	GroupID          string          `json:"group_id,omitempty"`
	OverridePolicy   *SchedulePolicy `json:"override_policy,omitempty"`
	ExcludedServices []string        `json:"excluded_services,omitempty"`
	Note             string          `json:"note,omitempty"`
}

type SchedulePolicy struct {
	Enabled           bool   `json:"enabled"`
	Mode              string `json:"mode"`           // update | check_only
	Frequency         string `json:"frequency"`      // daily | weekly | monthly | interval_hours | cron
	TimeOfDay         string `json:"time_of_day"`    // "04:00"
	Weekdays          []int  `json:"weekdays"`       // 0=Sun..6=Sat
	MonthDays         []int  `json:"month_days"`     // 1..31
	IntervalHours     int    `json:"interval_hours"` // e.g. 12, 24
	CronExpr          string `json:"cron_expr"`      // 5-field cron
	UseSynoStop       *bool  `json:"use_syno_stop,omitempty"`
	AutoRollback      *bool  `json:"auto_rollback,omitempty"`
	AutoPruneOldImage *bool  `json:"auto_prune_old_image,omitempty"`
	SkipPinnedTags    *bool  `json:"skip_pinned_tags,omitempty"`
	HealthWaitSeconds *int   `json:"health_wait_seconds,omitempty"`
}

// EffectivePolicy is the resolved policy for a target along with its inheritance source.
type EffectivePolicy struct {
	Source            string         `json:"source"` // target | group:<name> | global_compose | global_container | none
	Policy            SchedulePolicy `json:"policy"`
	UseSynoStop       bool           `json:"use_syno_stop"`
	AutoRollback      bool           `json:"auto_rollback"`
	AutoPruneOldImage bool           `json:"auto_prune_old_image"`
	SkipPinnedTags    bool           `json:"skip_pinned_tags"`
	HealthWaitSeconds int            `json:"health_wait_seconds"`
	NextRunAt         *time.Time     `json:"next_run_at,omitempty"`
}

// HistoryEntry records one check or update run for a target or group.
type HistoryEntry struct {
	ID            string          `json:"id"`
	Trigger       string          `json:"trigger"` // schedule | manual
	Action        string          `json:"action"`  // check | update
	TargetKey     string          `json:"target_key"`
	TargetType    string          `json:"target_type"` // compose | container | group
	TargetName    string          `json:"target_name"`
	Status        string          `json:"status"` // running | updated | up_to_date | available | rolled_back | failed | skipped
	StartedAt     time.Time       `json:"started_at"`
	FinishedAt    *time.Time      `json:"finished_at,omitempty"`
	DurationMs    int64           `json:"duration_ms"`
	Summary       string          `json:"summary"`
	Items         []HistoryDetail `json:"items,omitempty"`
	Logs          []string        `json:"logs,omitempty"`
	Error         string          `json:"error,omitempty"`
	SynoStopUsed  bool            `json:"syno_stop_used"`
	RolledBack    bool            `json:"rolled_back"`
}

type HistoryDetail struct {
	ContainerName string `json:"container_name"`
	ServiceName   string `json:"service_name,omitempty"`
	Image         string `json:"image"`
	OldImageID    string `json:"old_image_id,omitempty"`
	NewImageID    string `json:"new_image_id,omitempty"`
	RemoteDigest  string `json:"remote_digest,omitempty"`
	Status        string `json:"status"` // updated | up_to_date | available | skipped | rolled_back | failed
	Message       string `json:"message,omitempty"`
	ProxyUsed     string `json:"proxy_used,omitempty"`
}

// CheckStatus caches the latest known update availability per container/service.
type CheckStatus struct {
	ContainerName string    `json:"container_name"`
	TargetKey     string    `json:"target_key"`
	Image         string    `json:"image"`
	LocalDigest   string    `json:"local_digest,omitempty"`
	RemoteDigest  string    `json:"remote_digest,omitempty"`
	UpdateAvail   bool      `json:"update_available"`
	PinnedSkipped bool      `json:"pinned_skipped"`
	CheckedAt     time.Time `json:"checked_at"`
	Error         string    `json:"error,omitempty"`
}

func DefaultConfig() *AppConfig {
	return &AppConfig{
		Version:  1,
		Timezone: "Asia/Shanghai",
		Auth: AuthConfig{
			Enabled:  false,
			Username: "admin",
		},
		Scan: ScanConfig{
			ComposeDirs:    []string{"/volume3/docker", "/volume1/docker", "/volume2/docker"},
			IncludeStopped: true,
		},
		UpdateDefaults: UpdateDefaults{
			UseSynoStop:       true,
			HealthWaitSeconds: 45,
			AutoRollback:      true,
			AutoPruneOldImage: true,
			SkipPinnedTags:    true,
		},
		Proxy: ProxyConfig{
			DefaultProxy: "",
			Rules: []ProxyRule{
				{
					ID:              "rule-dockerhub",
					RegistryPattern: "docker.io",
					ProxyURL:        "",
					Enabled:         false,
					Note:            "Docker Hub 镜像拉取代理（例如 http://192.168.50.240:6152）",
				},
				{
					ID:              "rule-ghcr",
					RegistryPattern: "ghcr.io",
					ProxyURL:        "DIRECT",
					Enabled:         true,
					Note:            "GitHub Container Registry 直连",
				},
				{
					ID:              "rule-aliyun",
					RegistryPattern: "*.aliyuncs.com",
					ProxyURL:        "DIRECT",
					Enabled:         true,
					Note:            "阿里云国内镜像源直连",
				},
			},
		},
		Notifications: []NotifyChannel{},
		Groups:        []CustomGroup{},
		Targets:       map[string]*TargetConfig{},
		GlobalComposePolicy: SchedulePolicy{
			Enabled:   false,
			Mode:      "update",
			Frequency: "weekly",
			TimeOfDay: "04:00",
			Weekdays:  []int{0},
		},
		GlobalContainerPolicy: SchedulePolicy{
			Enabled:   false,
			Mode:      "update",
			Frequency: "weekly",
			TimeOfDay: "04:30",
			Weekdays:  []int{0},
		},
	}
}
