// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration that understands YAML strings such as "2s".
type Duration time.Duration

func (d Duration) Std() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err == nil {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		*d = Duration(parsed)
		return nil
	}

	var seconds int64
	if err := value.Decode(&seconds); err != nil {
		return fmt.Errorf("duration must be a string like \"2s\" or a number of seconds")
	}
	*d = Duration(time.Duration(seconds) * time.Second)
	return nil
}

type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Network       NetworkConfig       `yaml:"network"`
	Collection    CollectionConfig    `yaml:"collection"`
	Thresholds    ThresholdsConfig    `yaml:"thresholds"`
	Logging       LoggingConfig       `yaml:"logging"`
	Notifications NotificationsConfig `yaml:"notifications"`
	Actions       ActionsConfig       `yaml:"actions"`
}

type ActionsConfig struct {
	Enabled           bool     `yaml:"enabled"`
	AllowedContainers []string `yaml:"allowed_containers"`
	AllowedServices   []string `yaml:"allowed_services"`
}

type NotificationsConfig struct {
	Enabled  bool           `yaml:"enabled"`
	MinLevel string         `yaml:"min_level"`
	Cooldown Duration       `yaml:"cooldown"`
	Telegram TelegramConfig `yaml:"telegram"`
}

type TelegramConfig struct {
	BotToken string `yaml:"bot_token"`
	ChatID   string `yaml:"chat_id"`
}

type ServerConfig struct {
	Listen       string    `yaml:"listen"`
	PublicHost   string    `yaml:"public_host"`
	StateDir     string    `yaml:"state_dir"`
	DockerSocket string    `yaml:"docker_socket"`
	RateLimitRPS float64   `yaml:"rate_limit_rps"`
	MaxClients   int       `yaml:"max_clients"`
	AllowedIPs   []string  `yaml:"allowed_ips"`
	TLS          TLSConfig `yaml:"tls"`
}

type TLSConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Cert       string `yaml:"cert"`
	Key        string `yaml:"key"`
	MinVersion string `yaml:"min_version"`
	ClientCA   string `yaml:"client_ca"`
}

// NetworkConfig covers changing addresses: public IP detection, DDNS updates
// and local mDNS advertisement.
type NetworkConfig struct {
	PublicIP PublicIPConfig `yaml:"public_ip"`
	DDNS     DDNSConfig     `yaml:"ddns"`
	MDNS     MDNSConfig     `yaml:"mdns"`
}

type PublicIPConfig struct {
	Enabled      bool     `yaml:"enabled"`
	URL          string   `yaml:"url"`
	FallbackURLs []string `yaml:"fallback_urls"`
	Interval     Duration `yaml:"interval"`
}

type DDNSConfig struct {
	Enabled   bool              `yaml:"enabled"`
	UpdateURL string            `yaml:"update_url"`
	Hostname  string            `yaml:"hostname"`
	Method    string            `yaml:"method"`
	Headers   map[string]string `yaml:"headers"`
	Verify    bool              `yaml:"verify"`
	Interval  Duration          `yaml:"interval"`
}

type MDNSConfig struct {
	Enabled  bool     `yaml:"enabled"`
	Service  string   `yaml:"service"`
	Interval Duration `yaml:"interval"`
}

type CollectionConfig struct {
	Interval        Duration `yaml:"interval"`
	DockerInterval  Duration `yaml:"docker_interval"`
	GPUInterval     Duration `yaml:"gpu_interval"`
	ProcessInterval Duration `yaml:"process_interval"`
	ServiceInterval Duration `yaml:"service_interval"`
	SMARTInterval   Duration `yaml:"smart_interval"`
	TopProcesses    int      `yaml:"top_processes"`
	CollectServices bool     `yaml:"collect_services"`
}

type ThresholdsConfig struct {
	CPUPercent  float64 `yaml:"cpu_percent"`
	MemPercent  float64 `yaml:"mem_percent"`
	TempC       float64 `yaml:"temp_c"`
	DiskPercent float64 `yaml:"disk_percent"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func Default() Config {
	return Config{
		Server: ServerConfig{
			Listen:       "0.0.0.0:8787",
			StateDir:     defaultStateDir(),
			DockerSocket: "/var/run/docker.sock",
			RateLimitRPS: 20,
			MaxClients:   100,
			TLS: TLSConfig{
				Enabled:    true,
				MinVersion: "1.2",
			},
		},
		Network: NetworkConfig{
			PublicIP: PublicIPConfig{
				Enabled: true,
				URL:     "https://api.ipify.org",
				FallbackURLs: []string{
					"https://api64.ipify.org",
					"https://ifconfig.me/ip",
					"https://icanhazip.com",
				},
				Interval: Duration(5 * time.Minute),
			},
			DDNS: DDNSConfig{
				Enabled:  false,
				Method:   "GET",
				Verify:   true,
				Interval: Duration(5 * time.Minute),
			},
			MDNS: MDNSConfig{
				Enabled:  true,
				Service:  "_beholder._tcp",
				Interval: Duration(60 * time.Second),
			},
		},
		Collection: CollectionConfig{
			Interval:        Duration(2 * time.Second),
			DockerInterval:  Duration(5 * time.Second),
			GPUInterval:     Duration(5 * time.Second),
			ProcessInterval: Duration(10 * time.Second),
			ServiceInterval: Duration(30 * time.Second),
			SMARTInterval:   Duration(5 * time.Minute),
			TopProcesses:    10,
			CollectServices: true,
		},
		Thresholds: ThresholdsConfig{
			CPUPercent:  90,
			MemPercent:  90,
			TempC:       85,
			DiskPercent: 90,
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "text",
		},
		Notifications: NotificationsConfig{
			Enabled:  false,
			MinLevel: "warn",
			Cooldown: Duration(15 * time.Minute),
		},
		Actions: ActionsConfig{
			Enabled: false,
		},
	}
}

// Load reads the config file (if it exists), applies environment overrides and
// fills in derived defaults. An empty path means "no config file".
func Load(path string) (Config, error) {
	cfg := Default()

	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(data, &cfg); err != nil {
				return cfg, fmt.Errorf("parse %s: %w", path, err)
			}
		case os.IsNotExist(err):
			return cfg, fmt.Errorf("config file not found: %s", path)
		default:
			return cfg, fmt.Errorf("read %s: %w", path, err)
		}
	}

	applyEnv(&cfg)
	cfg.normalize()

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("BEHOLDER_LISTEN"); v != "" {
		cfg.Server.Listen = v
	}
	if v := os.Getenv("BEHOLDER_PUBLIC_HOST"); v != "" {
		cfg.Server.PublicHost = v
	}
	if v := os.Getenv("BEHOLDER_STATE_DIR"); v != "" {
		cfg.Server.StateDir = v
	}
	if v := os.Getenv("BEHOLDER_DOCKER_SOCKET"); v != "" {
		cfg.Server.DockerSocket = v
	}
	if v := os.Getenv("BEHOLDER_LOG_LEVEL"); v != "" {
		cfg.Logging.Level = v
	}
	if v := os.Getenv("BEHOLDER_PUBLIC_IP_URL"); v != "" {
		cfg.Network.PublicIP.URL = v
	}
	if v := os.Getenv("BEHOLDER_DDNS_UPDATE_URL"); v != "" {
		cfg.Network.DDNS.UpdateURL = v
	}
	if v := os.Getenv("BEHOLDER_MDNS_ENABLED"); v != "" {
		cfg.Network.MDNS.Enabled = strings.EqualFold(v, "1") || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
}

func (cfg *Config) normalize() {
	if cfg.Server.StateDir == "" {
		cfg.Server.StateDir = defaultStateDir()
	}
	cfg.Server.StateDir = expandHome(cfg.Server.StateDir)
	if cfg.Server.TLS.Cert == "" {
		cfg.Server.TLS.Cert = filepath.Join(cfg.Server.StateDir, "cert.pem")
	}
	if cfg.Server.TLS.Key == "" {
		cfg.Server.TLS.Key = filepath.Join(cfg.Server.StateDir, "key.pem")
	}
	if cfg.Server.RateLimitRPS <= 0 {
		cfg.Server.RateLimitRPS = 20
	}
	if cfg.Server.MaxClients <= 0 {
		cfg.Server.MaxClients = 100
	}
	if cfg.Server.TLS.MinVersion == "" {
		cfg.Server.TLS.MinVersion = "1.2"
	}
	if cfg.Collection.Interval.Std() < 500*time.Millisecond {
		cfg.Collection.Interval = Duration(500 * time.Millisecond)
	}
	if cfg.Collection.DockerInterval.Std() < time.Second {
		cfg.Collection.DockerInterval = Duration(5 * time.Second)
	}
	if cfg.Collection.GPUInterval.Std() < time.Second {
		cfg.Collection.GPUInterval = Duration(5 * time.Second)
	}
	if cfg.Collection.ProcessInterval.Std() < 2*time.Second {
		cfg.Collection.ProcessInterval = Duration(10 * time.Second)
	}
	if cfg.Collection.ServiceInterval.Std() < 10*time.Second {
		cfg.Collection.ServiceInterval = Duration(30 * time.Second)
	}
	if cfg.Collection.SMARTInterval.Std() < time.Minute {
		cfg.Collection.SMARTInterval = Duration(5 * time.Minute)
	}
	if cfg.Collection.TopProcesses < 0 {
		cfg.Collection.TopProcesses = 0
	}
	if cfg.Network.DDNS.Method == "" {
		cfg.Network.DDNS.Method = "GET"
	}
	cfg.Network.DDNS.Method = strings.ToUpper(cfg.Network.DDNS.Method)
	if cfg.Network.DDNS.Hostname == "" {
		cfg.Network.DDNS.Hostname = cfg.Server.PublicHost
	}
	cfg.Network.PublicIP.FallbackURLs = uniqueNonEmpty(cfg.Network.PublicIP.FallbackURLs)

	if cfg.Network.PublicIP.URL == "" {
		cfg.Network.PublicIP.URL = "https://api.ipify.org"
	}
	if cfg.Network.PublicIP.Interval.Std() < 30*time.Second {
		cfg.Network.PublicIP.Interval = Duration(30 * time.Second)
	}
	if cfg.Network.DDNS.Interval.Std() < 30*time.Second {
		cfg.Network.DDNS.Interval = Duration(30 * time.Second)
	}
	if cfg.Network.DDNS.Enabled {
		// DDNS needs the public IP even if the user did not enable the
		// standalone public IP display.
		cfg.Network.PublicIP.Enabled = true
	}
	if cfg.Network.MDNS.Service == "" {
		cfg.Network.MDNS.Service = "_beholder._tcp"
	}
	if cfg.Network.MDNS.Interval.Std() < 10*time.Second {
		cfg.Network.MDNS.Interval = Duration(10 * time.Second)
	}
	cfg.Notifications.MinLevel = strings.ToLower(
		strings.TrimSpace(cfg.Notifications.MinLevel),
	)
	if cfg.Notifications.MinLevel == "" ||
		cfg.Notifications.MinLevel == "warning" {
		cfg.Notifications.MinLevel = "warn"
	}
	if cfg.Notifications.Cooldown.Std() <= 0 {
		cfg.Notifications.Cooldown = Duration(15 * time.Minute)
	}
	cfg.Actions.AllowedContainers = uniqueNonEmpty(cfg.Actions.AllowedContainers)
	cfg.Actions.AllowedServices = uniqueNonEmpty(cfg.Actions.AllowedServices)
}

func (cfg Config) Validate() error {
	if strings.TrimSpace(cfg.Server.Listen) == "" {
		return fmt.Errorf("server.listen must not be empty")
	}
	if cfg.Server.TLS.Enabled {
		if cfg.Server.TLS.Cert == "" || cfg.Server.TLS.Key == "" {
			return fmt.Errorf("server.tls.cert and server.tls.key are required when TLS is enabled")
		}
	}
	switch strings.ToLower(cfg.Logging.Level) {
	case "", "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("logging.level must be one of debug, info, warn, error")
	}
	if cfg.Network.PublicIP.Enabled {
		if err := validateHTTPURL(cfg.Network.PublicIP.URL); err != nil {
			return fmt.Errorf("network.public_ip.url: %w", err)
		}
		for _, fallback := range cfg.Network.PublicIP.FallbackURLs {
			if err := validateHTTPURL(fallback); err != nil {
				return fmt.Errorf("network.public_ip.fallback_urls: %w", err)
			}
		}
	}
	if cfg.Network.DDNS.Enabled {
		if strings.TrimSpace(cfg.Network.DDNS.UpdateURL) == "" {
			return fmt.Errorf("network.ddns.update_url is required when DDNS is enabled")
		}
		if err := validateHTTPURL(cfg.Network.DDNS.UpdateURL); err != nil {
			return fmt.Errorf("network.ddns.update_url: %w", err)
		}
		switch cfg.Network.DDNS.Method {
		case "GET", "POST":
		default:
			return fmt.Errorf("network.ddns.method must be GET or POST")
		}
	}
	for _, allowed := range cfg.Server.AllowedIPs {
		if net.ParseIP(allowed) == nil {
			if _, _, err := net.ParseCIDR(allowed); err != nil {
				return fmt.Errorf("server.allowed_ips: %q is not an IP or CIDR", allowed)
			}
		}
	}
	switch cfg.Server.TLS.MinVersion {
	case "1.2", "1.3":
	default:
		return fmt.Errorf("server.tls.min_version must be 1.2 or 1.3")
	}
	switch cfg.Notifications.MinLevel {
	case "warn", "critical":
	default:
		return fmt.Errorf("notifications.min_level must be warn or critical")
	}
	if cfg.Notifications.Enabled {
		if strings.TrimSpace(cfg.Notifications.Telegram.BotToken) == "" {
			return fmt.Errorf("notifications.telegram.bot_token is required when notifications are enabled")
		}
		if strings.TrimSpace(cfg.Notifications.Telegram.ChatID) == "" {
			return fmt.Errorf("notifications.telegram.chat_id is required when notifications are enabled")
		}
	}
	return nil
}

func uniqueNonEmpty(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("scheme must be http or https")
	}
	if parsed.Host == "" {
		return fmt.Errorf("host is empty")
	}
	return nil
}

func defaultStateDir() string {
	if os.Geteuid() == 0 {
		return "/var/lib/beholder"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".beholder"
	}
	return filepath.Join(home, ".local", "state", "beholder")
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	return path
}
