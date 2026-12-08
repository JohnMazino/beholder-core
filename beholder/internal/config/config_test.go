// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "beholder.yaml")
	data := []byte(`
server:
  listen: "127.0.0.1:9999"
  public_host: "203.0.113.10"
  state_dir: "` + dir + `"
  rate_limit_rps: 5
  tls:
    enabled: false
network:
  public_ip:
    enabled: true
    url: "https://api.ipify.org"
    interval: "1m"
  ddns:
    enabled: true
    update_url: "https://example.com/ddns?ip={ip}"
    interval: "2m"
  mdns:
    enabled: false
collection:
  interval: "3s"
thresholds:
  cpu_percent: 80
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Server.Listen != "127.0.0.1:9999" {
		t.Fatalf("listen = %q", cfg.Server.Listen)
	}
	if cfg.Server.PublicHost != "203.0.113.10" {
		t.Fatalf("public host = %q", cfg.Server.PublicHost)
	}
	if cfg.Collection.Interval.Std() != 3*time.Second {
		t.Fatalf("interval = %v", cfg.Collection.Interval.Std())
	}
	if cfg.Thresholds.CPUPercent != 80 {
		t.Fatalf("cpu threshold = %v", cfg.Thresholds.CPUPercent)
	}
	if !cfg.Network.DDNS.Enabled {
		t.Fatal("ddns is not enabled")
	}
	if cfg.Network.DDNS.UpdateURL != "https://example.com/ddns?ip={ip}" {
		t.Fatalf("ddns update URL = %q", cfg.Network.DDNS.UpdateURL)
	}
	if cfg.Network.DDNS.Interval.Std() != 2*time.Minute {
		t.Fatalf("ddns interval = %v", cfg.Network.DDNS.Interval.Std())
	}
	if cfg.Network.MDNS.Enabled {
		t.Fatal("mdns should be disabled")
	}
}

func TestDDNSRequiresUpdateURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "beholder.yaml")
	data := []byte(`
server:
  listen: "127.0.0.1:9999"
  state_dir: "` + dir + `"
  tls:
    enabled: false
network:
  ddns:
    enabled: true
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("config with DDNS enabled and empty update URL was accepted")
	}
}

func TestDurationUnmarshal(t *testing.T) {
	var d Duration
	if err := yaml.Unmarshal([]byte(`"1500ms"`), &d); err != nil {
		t.Fatalf("unmarshal duration: %v", err)
	}
	if d.Std() != 1500*time.Millisecond {
		t.Fatalf("duration = %v", d.Std())
	}
}
