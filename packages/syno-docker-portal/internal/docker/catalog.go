package docker

import "strings"

type AppProfile struct {
	Key         string
	Name        string
	Category    string
	Icon        string
	DefaultPort int
	DefaultPath string
	Protocol    string
	IsInfra     bool
	Keywords    []string
}

// KnownApps maps self-hosted Docker apps to real brand icon keys in web/app-icons/manifest.json.
// More specific helper/sidecar images MUST appear before broader parent app keywords.
var KnownApps = []AppProfile{
	// Specific sidecars / helpers first
	{Key: "mt-photos-ai", Name: "MT Photos AI", Category: "基础服务", Icon: "mt-photos", IsInfra: true, Keywords: []string{"mt-photos-ai", "mtphotos_ai", "mt-photos-insightface", "mtphotos_face"}},
	{Key: "immich-ml", Name: "Immich ML", Category: "基础服务", Icon: "immich", IsInfra: true, Keywords: []string{"immich-machine-learning", "immich_machine_learning"}},
	{Key: "karakeep-chrome", Name: "Karakeep Chrome", Category: "基础服务", Icon: "chrome", IsInfra: true, Keywords: []string{"karakeep-chrome", "alpine-chrome", "browserless"}},
	{Key: "meilisearch", Name: "Meilisearch", Category: "基础服务", Icon: "meilisearch", IsInfra: true, Keywords: []string{"meilisearch"}},
	{Key: "huggingface-tei", Name: "Hugging Face Embed", Category: "基础服务", Icon: "huggingface", IsInfra: true, Keywords: []string{"text-embeddings-inference", "huggingface"}},
	{Key: "nginx-proxy-manager", Name: "Nginx Proxy Manager", Category: "网络与代理", Icon: "nginx-proxy-manager", DefaultPort: 81, Keywords: []string{"nginx-proxy-manager"}},

	// 影音娱乐
	{Key: "jellyfin", Name: "Jellyfin", Category: "影音娱乐", Icon: "jellyfin", DefaultPort: 8096, Keywords: []string{"jellyfin"}},
	{Key: "emby", Name: "Emby", Category: "影音娱乐", Icon: "emby", DefaultPort: 8096, Keywords: []string{"emby"}},
	{Key: "plex", Name: "Plex", Category: "影音娱乐", Icon: "plex", DefaultPort: 32400, DefaultPath: "/web", Keywords: []string{"plex"}},
	{Key: "immich", Name: "Immich", Category: "影音娱乐", Icon: "immich", DefaultPort: 2283, Keywords: []string{"immich-server", "immich_server", "immich"}},
	{Key: "mt-photos", Name: "MT Photos", Category: "影音娱乐", Icon: "mt-photos", DefaultPort: 8063, Keywords: []string{"mt-photos", "mtphotos", "mt_photos"}},
	{Key: "photoprism", Name: "PhotoPrism", Category: "影音娱乐", Icon: "photoprism", DefaultPort: 2342, Keywords: []string{"photoprism"}},
	{Key: "chevereto", Name: "Chevereto", Category: "影音娱乐", Icon: "chevereto", DefaultPort: 80, Keywords: []string{"chevereto"}},
	{Key: "navidrome", Name: "Navidrome", Category: "影音娱乐", Icon: "navidrome", DefaultPort: 4533, Keywords: []string{"navidrome"}},
	{Key: "audiobookshelf", Name: "Audiobookshelf", Category: "影音娱乐", Icon: "audiobookshelf", DefaultPort: 13378, Keywords: []string{"audiobookshelf"}},
	{Key: "calibre-web", Name: "Calibre-Web", Category: "影音娱乐", Icon: "calibre-web", DefaultPort: 8083, Keywords: []string{"calibre-web", "calibreweb"}},
	{Key: "komga", Name: "Komga", Category: "影音娱乐", Icon: "komga", DefaultPort: 25600, Keywords: []string{"komga"}},
	{Key: "kavita", Name: "Kavita", Category: "影音娱乐", Icon: "kavita", DefaultPort: 5000, Keywords: []string{"kavita"}},
	{Key: "moviepilot", Name: "MoviePilot", Category: "影音娱乐", Icon: "video", DefaultPort: 3000, Keywords: []string{"moviepilot"}},
	{Key: "nastool", Name: "NAS Tools", Category: "影音娱乐", Icon: "video", DefaultPort: 3000, Keywords: []string{"nas-tools", "nastool"}},
	{Key: "sonarr", Name: "Sonarr", Category: "影音娱乐", Icon: "sonarr", DefaultPort: 8989, Keywords: []string{"sonarr"}},
	{Key: "radarr", Name: "Radarr", Category: "影音娱乐", Icon: "radarr", DefaultPort: 7878, Keywords: []string{"radarr"}},
	{Key: "prowlarr", Name: "Prowlarr", Category: "影音娱乐", Icon: "prowlarr", DefaultPort: 9696, Keywords: []string{"prowlarr"}},
	{Key: "jackett", Name: "Jackett", Category: "影音娱乐", Icon: "jackett", DefaultPort: 9117, Keywords: []string{"jackett"}},
	{Key: "bazarr", Name: "Bazarr", Category: "影音娱乐", Icon: "bazarr", DefaultPort: 6767, Keywords: []string{"bazarr"}},

	// 下载与网盘
	{Key: "qbittorrent", Name: "qBittorrent", Category: "下载与网盘", Icon: "qbittorrent", DefaultPort: 8080, Keywords: []string{"qbittorrent"}},
	{Key: "transmission", Name: "Transmission", Category: "下载与网盘", Icon: "transmission", DefaultPort: 9091, Keywords: []string{"transmission"}},
	{Key: "aria2", Name: "Aria2 / AriaNg", Category: "下载与网盘", Icon: "aria2", DefaultPort: 6880, Keywords: []string{"ariang", "aria2"}},
	{Key: "alist", Name: "AList", Category: "下载与网盘", Icon: "alist", DefaultPort: 5244, Keywords: []string{"alist", "openlist"}},
	{Key: "clouddrive2", Name: "CloudDrive2", Category: "下载与网盘", Icon: "cloud", DefaultPort: 19798, Keywords: []string{"clouddrive"}},
	{Key: "cloudreve", Name: "Cloudreve", Category: "下载与网盘", Icon: "cloud", DefaultPort: 5212, Keywords: []string{"cloudreve"}},
	{Key: "nextcloud", Name: "Nextcloud", Category: "下载与网盘", Icon: "nextcloud", DefaultPort: 80, Keywords: []string{"nextcloud"}},
	{Key: "filebrowser", Name: "FileBrowser", Category: "下载与网盘", Icon: "filebrowser", DefaultPort: 80, Keywords: []string{"filebrowser"}},
	{Key: "syncthing", Name: "Syncthing", Category: "下载与网盘", Icon: "syncthing", DefaultPort: 8384, Keywords: []string{"syncthing"}},
	{Key: "minio", Name: "MinIO", Category: "下载与网盘", Icon: "minio", DefaultPort: 9001, Keywords: []string{"minio"}},

	// 效率与笔记
	{Key: "vaultwarden", Name: "Vaultwarden", Category: "效率与笔记", Icon: "vaultwarden", DefaultPort: 80, Keywords: []string{"vaultwarden", "bitwarden"}},
	{Key: "linkwarden", Name: "Linkwarden", Category: "效率与笔记", Icon: "linkwarden", DefaultPort: 3000, Keywords: []string{"linkwarden"}},
	{Key: "karakeep", Name: "Karakeep", Category: "效率与笔记", Icon: "karakeep", DefaultPort: 3030, Keywords: []string{"karakeep", "hoarder"}},
	{Key: "readeck", Name: "Readeck", Category: "效率与笔记", Icon: "readeck", DefaultPort: 8000, Keywords: []string{"readeck"}},
	{Key: "slash", Name: "Slash", Category: "效率与笔记", Icon: "slash", DefaultPort: 5231, Keywords: []string{"yourselfhosted/slash", "slash"}},
	{Key: "joplin", Name: "Joplin Server", Category: "效率与笔记", Icon: "joplin", DefaultPort: 22300, Keywords: []string{"joplin"}},
	{Key: "wallabag", Name: "Wallabag", Category: "效率与笔记", Icon: "wallabag", DefaultPort: 80, Keywords: []string{"wallabag"}},
	{Key: "ttrss", Name: "Tiny Tiny RSS", Category: "效率与笔记", Icon: "ttrss", DefaultPort: 80, Keywords: []string{"ttrss", "tiny-tiny-rss"}},
	{Key: "memos", Name: "Memos", Category: "效率与笔记", Icon: "memos", DefaultPort: 5230, Keywords: []string{"memos"}},
	{Key: "trilium", Name: "Trilium Notes", Category: "效率与笔记", Icon: "trilium", DefaultPort: 8080, Keywords: []string{"trilium"}},
	{Key: "siyuan", Name: "思源笔记", Category: "效率与笔记", Icon: "siyuan", DefaultPort: 6806, Keywords: []string{"siyuan"}},
	{Key: "outline", Name: "Outline", Category: "效率与笔记", Icon: "outline", DefaultPort: 3000, Keywords: []string{"outline"}},
	{Key: "paperless", Name: "Paperless-ngx", Category: "效率与笔记", Icon: "paperless-ngx", DefaultPort: 8000, Keywords: []string{"paperless"}},
	{Key: "stirling-pdf", Name: "Stirling PDF", Category: "效率与笔记", Icon: "stirling-pdf", DefaultPort: 8080, Keywords: []string{"stirling-pdf", "stirlingpdf"}},
	{Key: "it-tools", Name: "IT-Tools", Category: "效率与笔记", Icon: "it-tools", DefaultPort: 80, Keywords: []string{"it-tools"}},
	{Key: "excalidraw", Name: "Excalidraw", Category: "效率与笔记", Icon: "excalidraw", DefaultPort: 80, Keywords: []string{"excalidraw"}},
	{Key: "freshrss", Name: "FreshRSS", Category: "效率与笔记", Icon: "freshrss", DefaultPort: 80, Keywords: []string{"freshrss"}},
	{Key: "miniflux", Name: "Miniflux", Category: "效率与笔记", Icon: "miniflux", DefaultPort: 8080, Keywords: []string{"miniflux"}},

	// 智能家居
	{Key: "homeassistant", Name: "Home Assistant", Category: "智能家居", Icon: "home-assistant", DefaultPort: 8123, Keywords: []string{"home-assistant", "homeassistant"}},
	{Key: "zigbee2mqtt", Name: "Zigbee2MQTT", Category: "智能家居", Icon: "zigbee2mqtt", DefaultPort: 8080, Keywords: []string{"zigbee2mqtt"}},
	{Key: "nodered", Name: "Node-RED", Category: "智能家居", Icon: "node-red", DefaultPort: 1880, Keywords: []string{"node-red", "nodered"}},
	{Key: "frigate", Name: "Frigate NVR", Category: "智能家居", Icon: "frigate", DefaultPort: 5000, Keywords: []string{"frigate"}},

	// 网络与代理
	{Key: "adguardhome", Name: "AdGuard Home", Category: "网络与代理", Icon: "adguard-home", DefaultPort: 3000, Keywords: []string{"adguardhome", "adguard"}},
	{Key: "pihole", Name: "Pi-hole", Category: "网络与代理", Icon: "pi-hole", DefaultPort: 80, DefaultPath: "/admin", Keywords: []string{"pihole"}},
	{Key: "sub-store", Name: "Sub-Store", Category: "网络与代理", Icon: "sub-store", DefaultPort: 3001, Keywords: []string{"sub-store", "substore"}},
	{Key: "subconverter", Name: "SubConverter", Category: "网络与代理", Icon: "clash", DefaultPort: 25500, DefaultPath: "/dashboard", Keywords: []string{"subconverter", "sub2clash"}},
	{Key: "subs-check", Name: "Subs-Check", Category: "网络与代理", Icon: "clash", DefaultPort: 8199, DefaultPath: "/admin", Keywords: []string{"subs-check"}},
	{Key: "mosdns", Name: "MosDNS", Category: "网络与代理", Icon: "mosdns", IsInfra: true, Keywords: []string{"mosdns"}},
	{Key: "smartdns", Name: "SmartDNS", Category: "网络与代理", Icon: "smartdns", DefaultPort: 6080, Keywords: []string{"smartdns"}},
	{Key: "librespeed", Name: "LibreSpeed", Category: "网络与代理", Icon: "librespeed", DefaultPort: 80, Keywords: []string{"adolfintel/speedtest", "librespeed"}},
	{Key: "openspeedtest", Name: "OpenSpeedTest", Category: "网络与代理", Icon: "openspeedtest", DefaultPort: 3000, Keywords: []string{"openspeedtest"}},
	{Key: "network-optimizer", Name: "Network Optimizer", Category: "网络与代理", Icon: "speedtest", DefaultPort: 3005, Keywords: []string{"network-optimizer", "ozark-connect/speedtest"}},
	{Key: "iperf3", Name: "iPerf3", Category: "网络与代理", Icon: "speedtest", IsInfra: true, Keywords: []string{"iperf3"}},
	{Key: "rustdesk", Name: "RustDesk Server", Category: "网络与代理", Icon: "rustdesk", IsInfra: true, Keywords: []string{"rustdesk"}},
	{Key: "acme", Name: "acme.sh", Category: "网络与代理", Icon: "letsencrypt", IsInfra: true, Keywords: []string{"acme.sh", "acme"}},
	{Key: "lucky", Name: "Lucky", Category: "网络与代理", Icon: "network", DefaultPort: 16601, Keywords: []string{"gdy666/lucky", "lucky"}},
	{Key: "traefik", Name: "Traefik", Category: "网络与代理", Icon: "traefik", DefaultPort: 8080, Keywords: []string{"traefik"}},
	{Key: "clash", Name: "Clash / Mihomo", Category: "网络与代理", Icon: "clash", DefaultPort: 9090, Keywords: []string{"metacubexd", "yacd", "mihomo", "clash"}},
	{Key: "easytier", Name: "EasyTier", Category: "网络与代理", Icon: "easytier", DefaultPort: 9879, Keywords: []string{"easytier"}},
	{Key: "wg-easy", Name: "WireGuard", Category: "网络与代理", Icon: "wireguard", DefaultPort: 51821, Keywords: []string{"wg-easy", "wireguard"}},
	{Key: "ddns-go", Name: "DDNS-Go", Category: "网络与代理", Icon: "ddns-go", DefaultPort: 9876, Keywords: []string{"ddns-go"}},
	{Key: "sun-panel", Name: "Sun-Panel", Category: "网络与代理", Icon: "dashboard", DefaultPort: 3002, Keywords: []string{"sun-panel"}},
	{Key: "homepage", Name: "Homepage", Category: "网络与代理", Icon: "dashboard", DefaultPort: 3000, Keywords: []string{"gethomepage/homepage"}},

	// AI 与开发
	{Key: "cli-proxy-api", Name: "CLI Proxy API", Category: "AI 与开发", Icon: "ai", DefaultPort: 8317, Keywords: []string{"cli-proxy-api"}},
	{Key: "open-webui", Name: "Open WebUI", Category: "AI 与开发", Icon: "open-webui", DefaultPort: 8080, Keywords: []string{"open-webui", "openwebui"}},
	{Key: "lobechat", Name: "LobeChat", Category: "AI 与开发", Icon: "lobechat", DefaultPort: 3210, Keywords: []string{"lobe-chat", "lobechat"}},
	{Key: "dify", Name: "Dify", Category: "AI 与开发", Icon: "dify", DefaultPort: 80, Keywords: []string{"dify-web", "dify"}},
	{Key: "new-api", Name: "New API / One API", Category: "AI 与开发", Icon: "ai", DefaultPort: 3000, Keywords: []string{"new-api", "one-api"}},
	{Key: "n8n", Name: "n8n", Category: "AI 与开发", Icon: "n8n", DefaultPort: 5678, Keywords: []string{"n8n"}},
	{Key: "ollama", Name: "Ollama", Category: "AI 与开发", Icon: "ollama", DefaultPort: 11434, Keywords: []string{"ollama"}},
	{Key: "gitea", Name: "Gitea", Category: "AI 与开发", Icon: "gitea", DefaultPort: 3000, Keywords: []string{"gitea"}},
	{Key: "gogs", Name: "Gogs", Category: "AI 与开发", Icon: "gogs", DefaultPort: 3000, Keywords: []string{"gogs"}},
	{Key: "gitlab", Name: "GitLab", Category: "AI 与开发", Icon: "gitlab", DefaultPort: 80, Keywords: []string{"gitlab"}},
	{Key: "code-server", Name: "Code Server", Category: "AI 与开发", Icon: "code-server", DefaultPort: 8443, Keywords: []string{"code-server"}},

	// 系统与运维
	{Key: "portainer", Name: "Portainer", Category: "系统与运维", Icon: "portainer", DefaultPort: 9000, Keywords: []string{"portainer"}},
	{Key: "dockge", Name: "Dockge", Category: "系统与运维", Icon: "dockge", DefaultPort: 5001, Keywords: []string{"dockge"}},
	{Key: "uptime-kuma", Name: "Uptime Kuma", Category: "系统与运维", Icon: "uptime-kuma", DefaultPort: 3001, Keywords: []string{"uptime-kuma"}},
	{Key: "grafana", Name: "Grafana", Category: "系统与运维", Icon: "grafana", DefaultPort: 3000, Keywords: []string{"grafana"}},
	{Key: "prometheus", Name: "Prometheus", Category: "系统与运维", Icon: "prometheus", DefaultPort: 9090, Keywords: []string{"prometheus"}},
	{Key: "dozzle", Name: "Dozzle", Category: "系统与运维", Icon: "dozzle", DefaultPort: 8080, Keywords: []string{"dozzle"}},
	{Key: "adminer", Name: "Adminer", Category: "系统与运维", Icon: "adminer", DefaultPort: 8080, Keywords: []string{"adminer"}},
	{Key: "phpmyadmin", Name: "phpMyAdmin", Category: "系统与运维", Icon: "phpmyadmin", DefaultPort: 80, Keywords: []string{"phpmyadmin"}},

	// 基础服务 (non-web infra)
	{Key: "postgres", Name: "PostgreSQL", Category: "基础服务", Icon: "postgres", IsInfra: true, Keywords: []string{"postgres", "pgvecto"}},
	{Key: "mysql", Name: "MySQL", Category: "基础服务", Icon: "mysql", IsInfra: true, Keywords: []string{"mysql"}},
	{Key: "mariadb", Name: "MariaDB", Category: "基础服务", Icon: "mariadb", IsInfra: true, Keywords: []string{"mariadb"}},
	{Key: "redis", Name: "Redis", Category: "基础服务", Icon: "redis", IsInfra: true, Keywords: []string{"redis", "valkey"}},
	{Key: "mongo", Name: "MongoDB", Category: "基础服务", Icon: "mongodb", IsInfra: true, Keywords: []string{"mongo"}},
	{Key: "watchtower", Name: "Watchtower", Category: "基础服务", Icon: "watchtower", IsInfra: true, Keywords: []string{"watchtower"}},
	{Key: "cloudflared", Name: "Cloudflared", Category: "基础服务", Icon: "cloudflared", IsInfra: true, Keywords: []string{"cloudflared"}},
	{Key: "nginx", Name: "Nginx", Category: "网络与代理", Icon: "nginx", DefaultPort: 80, Keywords: []string{"nginx"}},
	{Key: "alpine", Name: "Alpine Task", Category: "基础服务", Icon: "alpine", IsInfra: true, Keywords: []string{"alpine"}},
}

// isGenericBaseImage returns true for generic proxy/runtime images (like nginx, alpine)
// whose real app identity is better inferred from the container name (e.g. sub-store-proxy, mtphotos_edge).
func isGenericBaseImage(imgLower string) bool {
	if strings.Contains(imgLower, "nginx-proxy-manager") {
		return false
	}
	for _, base := range []string{"nginx", "alpine", "caddy", "busybox", "debian", "ubuntu"} {
		if imgLower == base ||
			strings.HasSuffix(imgLower, "/"+base) ||
			strings.Contains(imgLower, "/"+base+"-") ||
			strings.HasPrefix(imgLower, base+"-") {
			return true
		}
	}
	return false
}

// MatchApp matches a container's image and name against the known app catalog.
func MatchApp(image, name string) (AppProfile, bool) {
	imgLower := strings.ToLower(image)
	nameLower := strings.ToLower(name)
	// Strip tag from image for cleaner matching
	if idx := strings.LastIndex(imgLower, ":"); idx > strings.LastIndex(imgLower, "/") {
		imgLower = imgLower[:idx]
	}

	// For generic base images (e.g. nginx:alpine, nginx-http3, alpine:latest),
	// edge proxy sidecars (*-edge / *_edge) are infra helpers so they don't duplicate
	// the primary app container on the portal.
	if isGenericBaseImage(imgLower) {
		if strings.HasSuffix(nameLower, "-edge") || strings.HasSuffix(nameLower, "_edge") {
			return AppProfile{
				Key:      "edge-proxy",
				Name:     prettifyName(name),
				Category: "基础服务",
				Icon:     "nginx",
				IsInfra:  true,
			}, true
		}
		for _, p := range KnownApps {
			for _, kw := range p.Keywords {
				if strings.Contains(nameLower, kw) {
					return p, true
				}
			}
		}
	}

	// Pass 1: exact or strong match on image repository
	for _, p := range KnownApps {
		for _, kw := range p.Keywords {
			if strings.Contains(imgLower, kw) {
				return p, true
			}
		}
	}
	// Pass 2: match on container name
	for _, p := range KnownApps {
		for _, kw := range p.Keywords {
			if strings.Contains(nameLower, kw) {
				return p, true
			}
		}
	}
	return AppProfile{}, false
}
