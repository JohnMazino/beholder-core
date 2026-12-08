// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"beholder-core/beholder/internal/netmon"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
}

var doctorJSON bool

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose configuration, network, TLS, Docker and collectors",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		store, err := openState(cfg)
		if err != nil {
			return err
		}
		identity, err := localIdentity(store)
		if err != nil {
			return err
		}
		mdnsHost := netmon.MDNSHost(identity.ID)

		var checks []doctorCheck
		add := func(name, status, detail string) {
			checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
		}

		add("config", "ok", "configuration loaded")
		add("server_id", "ok", identity.ID)
		add("mDNS name", "ok", mdnsHost)

		autoIP := ""
		if cfg.Network.PublicIP.Enabled {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			ip, detectErr := netmon.DetectPublicIPFromConfig(ctx, cfg.Network.PublicIP)
			cancel()
			if detectErr != nil {
				add("public IP", "warn", detectErr.Error())
			} else {
				autoIP = ip
				add("public IP", "ok", ip)
				if netmon.IsCGNAT(ip) {
					add("CGNAT", "warn", "public IP is in 100.64.0.0/10; inbound access needs a relay")
				}
			}
		}

		if cfg.Server.PublicHost != "" {
			add("public_host", "ok", cfg.Server.PublicHost)
			if net.ParseIP(cfg.Server.PublicHost) == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				addrs, lookupErr := net.DefaultResolver.LookupHost(ctx, cfg.Server.PublicHost)
				cancel()
				if lookupErr != nil {
					add("public_host DNS", "fail", lookupErr.Error())
				} else {
					add("public_host DNS", "ok", strings.Join(addrs, ", "))
				}
			}
		}

		if avahiResolve, err := exec.LookPath("avahi-resolve"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			output, resolveErr := exec.CommandContext(ctx, avahiResolve, "-4", "-n", mdnsHost).Output()
			cancel()
			if resolveErr != nil {
				add("mDNS resolve", "warn", resolveErr.Error())
			} else {
				add("mDNS resolve", "ok", strings.TrimSpace(string(output)))
			}
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			addrs, lookupErr := net.DefaultResolver.LookupHost(ctx, mdnsHost)
			cancel()
			if lookupErr != nil {
				add("mDNS resolve", "warn", lookupErr.Error())
			} else {
				add("mDNS resolve", "ok", strings.Join(addrs, ", "))
			}
		}

		if details, certErr := store.CertDetails(); certErr != nil {
			add("certificate", "fail", certErr.Error())
		} else {
			add("certificate", "ok", details.Fingerprint)
			hosts := []string{cfg.Server.PublicHost, mdnsHost}
			if cfg.Server.PublicHost == "" {
				hosts = append(hosts, autoIP)
			}
			if !store.CertCovers(hosts...) {
				add("certificate SAN", "warn", "certificate does not cover the current hosts; run 'beholder cert regenerate'")
			} else {
				add("certificate SAN", "ok", "covers public_host/mDNS/auto IP")
			}
		}

		scheme := "https"
		if !cfg.Server.TLS.Enabled {
			scheme = "http"
		}
		healthURL := fmt.Sprintf("%s://127.0.0.1:%d/api/v1/health", scheme, listenPort(cfg.Server.Listen))
		client := &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}
		if resp, healthErr := client.Get(healthURL); healthErr != nil {
			add("local API", "fail", healthErr.Error())
		} else {
			resp.Body.Close()
			add("local API", "ok", healthURL)
		}

		if err := checkDocker(cfg.Server.DockerSocket); err != nil {
			add("docker", "warn", err.Error())
		} else {
			add("docker", "ok", "daemon reachable")
		}

		if checkNVIDIA() {
			add("GPU", "ok", "nvidia-smi available")
		} else if hasAMDVendor() {
			add("GPU", "ok", "AMD/Intel DRM device found")
		} else {
			add("GPU", "warn", "no NVIDIA/AMD GPU detected")
		}

		collectCtx, collectCancel := context.WithTimeout(context.Background(), 10*time.Second)
		snapshot := newCollector(cfg).Collect(collectCtx, identity)
		collectCancel()
		for name, value := range map[string]string{
			"cpu": snapshot.CollectorStatus.CPU, "memory": snapshot.CollectorStatus.Memory,
			"disk": snapshot.CollectorStatus.Disk, "network": snapshot.CollectorStatus.Network,
			"gpu": snapshot.CollectorStatus.GPU, "docker": snapshot.CollectorStatus.Docker,
			"processes": snapshot.CollectorStatus.Processes, "services": snapshot.CollectorStatus.Services,
			"sensors": snapshot.CollectorStatus.Sensors, "raid": snapshot.CollectorStatus.RAID,
			"zfs": snapshot.CollectorStatus.ZFS, "smart": snapshot.CollectorStatus.SMART,
		} {
			if value == "ok" || value == "disabled" {
				add("collector "+name, "ok", value)
			} else {
				add("collector "+name, "warn", value)
			}
		}

		if out, svcErr := exec.Command("systemctl", "is-active", "beholder.service").Output(); svcErr != nil {
			add("beholder.service", "warn", strings.TrimSpace(string(out)))
		} else {
			add("beholder.service", "ok", strings.TrimSpace(string(out)))
		}

		fails := 0
		warns := 0
		for _, check := range checks {
			switch check.Status {
			case "fail":
				fails++
			case "warn":
				warns++
			}
		}

		if doctorJSON {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(map[string]any{
				"checks": checks,
				"fails":  fails,
				"warns":  warns,
			})
		}

		for _, check := range checks {
			fmt.Printf("%-24s %-5s %s\n", check.Name, strings.ToUpper(check.Status), check.Detail)
		}
		fmt.Printf("\n%d failed, %d warnings\n", fails, warns)
		if fails > 0 {
			return fmt.Errorf("%d checks failed", fails)
		}
		return nil
	},
}

func checkDocker(socket string) error {
	if socket == "" {
		return fmt.Errorf("docker socket not configured")
	}
	if _, err := os.Stat(socket); err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", socket)
			},
			DisableCompression: true,
		},
	}
	resp, err := client.Get("http://docker/_ping")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker ping returned %s", resp.Status)
	}
	return nil
}

func checkNVIDIA() bool {
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		return false
	}
	return exec.Command("nvidia-smi", "-L").Run() == nil
}

func hasAMDVendor() bool {
	devices, _ := exec.Command("sh", "-c", "cat /sys/class/drm/card*/device/vendor 2>/dev/null").Output()
	value := string(devices)
	return strings.Contains(value, "0x1002") || strings.Contains(value, "0x8086")
}

func init() {
	doctorCmd.Flags().BoolVar(&doctorJSON, "json", false, "print JSON")
	rootCmd.AddCommand(doctorCmd)
}
