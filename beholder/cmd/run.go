// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"beholder-core/beholder/internal/metrics"
	"beholder-core/beholder/internal/netmon"
	"beholder-core/beholder/internal/notify"
	"beholder-core/beholder/internal/server"
)

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run metric collection and the HTTPS/WebSocket API",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		log := newLogger(cfg.Logging.Level)

		store, err := openState(cfg)
		if err != nil {
			return err
		}
		identity, err := localIdentity(store)
		if err != nil {
			return err
		}

		mdnsHost := netmon.MDNSHost(identity.ID)

		autoHost := cfg.Server.PublicHost == ""
		autoIP := ""
		if autoHost && cfg.Network.PublicIP.Enabled {
			detectCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			ip, detectErr := netmon.DetectPublicIPFromConfig(detectCtx, cfg.Network.PublicIP)
			cancel()
			if detectErr != nil {
				log.Warn("public IP auto-detection failed; falling back to mDNS/local", "err", detectErr)
			} else {
				autoIP = ip
				log.Info("public IP auto-detected", "ip", ip)
				if netmon.IsCGNAT(ip) {
					log.Warn("detected public IP is in the CGNAT range; inbound connections will not work without a relay")
				}
				if !cfg.Network.DDNS.Enabled {
					log.Info("the pairing QR will use this IP; for a dynamic IP enable DDNS so the address survives changes")
				}
			}
		}

		if autoHost && autoIP == "" && !cfg.Network.MDNS.Enabled {
			log.Warn("server.public_host is empty, public IP auto-detection failed, and mDNS is disabled: the app will have no address to connect to")
		}
		if cfg.Network.DDNS.Enabled {
			if cfg.Server.PublicHost == "" || net.ParseIP(cfg.Server.PublicHost) != nil {
				log.Warn("DDNS is enabled, but server.public_host is empty or an IP; set it to your stable DDNS hostname")
			}
		}

		fingerprint := ""
		if cfg.Server.TLS.Enabled {
			extraHosts := []string{mdnsHost}
			if autoIP != "" {
				extraHosts = append(extraHosts, autoIP)
			}
			certFile, keyFile, fp, regenerated, err := store.EnsureCertRegenerateIfNeeded(cfg.Server.PublicHost, extraHosts...)
			if err != nil {
				return fmt.Errorf("prepare TLS: %w", err)
			}
			cfg.Server.TLS.Cert = certFile
			cfg.Server.TLS.Key = keyFile
			fingerprint = fp
			if regenerated {
				log.Warn("TLS certificate was regenerated because the requested hosts were missing; previously paired devices must pair again")
			}
			log.Info("TLS certificate ready", "fingerprint", fingerprint)
		}

		tokens, err := store.ListTokens()
		if err == nil && len(tokens) == 0 {
			log.Warn(`no devices paired yet; run "beholder pair" to create a link and QR code`)
		}

		collector := newCollector(cfg)
		srv := server.New(cfg.Server, log, store, identity)
		srv.SetDockerLogs(func(ctx context.Context, id string, tail int) (string, error) {
			return metrics.DockerLogs(ctx, cfg.Server.DockerSocket, id, tail)
		})
		srv.SetActions(cfg.Actions)
		srv.SetDockerAction(func(ctx context.Context, id, action string) error {
			return metrics.DockerAction(ctx, cfg.Server.DockerSocket, id, action)
		})
		srv.SetServiceActions(metrics.ServiceAction, metrics.ServiceLogs)
		srv.SetAuditLog(filepath.Join(cfg.Server.StateDir, "audit.log"))

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		notifier := notify.New(
			cfg.Notifications,
			log,
			filepath.Join(cfg.Server.StateDir, "notify.json"),
		)
		go notifier.Run(ctx)

		network := netmon.New(netmon.Options{
			Config:          cfg.Network,
			Logger:          log,
			ServerID:        identity.ID,
			ServerName:      identity.Name,
			Port:            listenPort(cfg.Server.Listen),
			TLS:             cfg.Server.TLS.Enabled,
			Fingerprint:     fingerprint,
			MDNSHost:        mdnsHost,
			InitialPublicIP: autoIP,
			AutoHost:        autoHost,
		})
		srv.SetInfoExtra(func() any { return network.Status() })
		go network.Run(ctx)

		go func() {
			collect := func() {
				tickCtx, cancel := context.WithTimeout(ctx, collectTimeout(cfg.Collection.Interval.Std()))
				defer cancel()
				snapshot := collector.Collect(tickCtx, identity)
				srv.Publish(snapshot)
				notifier.Offer(snapshot)
			}

			collect()
			ticker := time.NewTicker(cfg.Collection.Interval.Std())
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					collect()
				}
			}
		}()

		return srv.Run(ctx)
	},
}

func collectTimeout(interval time.Duration) time.Duration {
	if interval < 5*time.Second {
		return 5 * time.Second
	}
	return interval
}

func init() {
	rootCmd.AddCommand(runCmd)
}
