// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Configuration utilities",
}

var configCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "Load and validate the configuration",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		fmt.Println("Configuration OK")
		fmt.Printf("  listen:            %s\n", cfg.Server.Listen)
		fmt.Printf("  public_host:       %s\n", valueOrAuto(cfg.Server.PublicHost))
		fmt.Printf("  state_dir:         %s\n", cfg.Server.StateDir)
		fmt.Printf("  tls:               %v (min %s)\n", cfg.Server.TLS.Enabled, cfg.Server.TLS.MinVersion)
		fmt.Printf("  allowed_ips:       %s\n", valueOrAll(cfg.Server.AllowedIPs))
		fmt.Printf("  max_clients:       %d\n", cfg.Server.MaxClients)
		fmt.Printf("  interval:          %s\n", cfg.Collection.Interval.Std())
		fmt.Printf("  docker_interval:   %s\n", cfg.Collection.DockerInterval.Std())
		fmt.Printf("  gpu_interval:      %s\n", cfg.Collection.GPUInterval.Std())
		fmt.Printf("  top_processes:     %d\n", cfg.Collection.TopProcesses)
		fmt.Printf("  collect_services:  %v\n", cfg.Collection.CollectServices)
		fmt.Printf("  public_ip:         %v (%s)\n", cfg.Network.PublicIP.Enabled, cfg.Network.PublicIP.URL)
		fmt.Printf("  public_ip_fallbacks: %d URLs\n", len(cfg.Network.PublicIP.FallbackURLs))
		fmt.Printf("  ddns:              %v", cfg.Network.DDNS.Enabled)
		if cfg.Network.DDNS.Enabled {
			fmt.Printf(" (hostname %s, method %s)", cfg.Network.DDNS.Hostname, cfg.Network.DDNS.Method)
		}
		fmt.Println()
		fmt.Printf("  mdns:              %v (%s)\n", cfg.Network.MDNS.Enabled, cfg.Network.MDNS.Service)
		fmt.Printf("  notifications:     %v (telegram)", cfg.Notifications.Enabled)
		fmt.Println()
		fmt.Printf("  actions:           %v\n", cfg.Actions.Enabled)
		fmt.Printf("  allowed_containers: %s\n", valueOrAll(cfg.Actions.AllowedContainers))
		fmt.Printf("  allowed_services:   %s\n", valueOrAll(cfg.Actions.AllowedServices))
		return nil
	},
}

func valueOrAuto(value string) string {
	if strings.TrimSpace(value) == "" {
		return "auto (public IP / mDNS)"
	}
	return value
}

func valueOrAll(values []string) string {
	if len(values) == 0 {
		return "all"
	}
	return strings.Join(values, ", ")
}

func init() {
	configCmd.AddCommand(configCheckCmd)
	rootCmd.AddCommand(configCmd)
}
