// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"beholder-core/beholder/internal/netmon"
)

var certCmd = &cobra.Command{
	Use:   "cert",
	Short: "Inspect or regenerate the TLS certificate",
}

var certInfoCmd = &cobra.Command{
	Use:   "info",
	Short: "Print certificate fingerprint and SANs",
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
		details, err := store.CertDetails()
		if err != nil {
			return err
		}
		fmt.Printf("Certificate: %s\n", store.CertPath())
		fmt.Printf("Fingerprint: %s\n", details.Fingerprint)
		fmt.Printf("Expires: %s\n", details.NotAfter.Local().Format("2006-01-02 15:04"))
		fmt.Printf("DNS names: %s\n", strings.Join(details.DNSNames, ", "))
		fmt.Printf("IP addresses: %s\n", strings.Join(details.IPs, ", "))
		return nil
	},
}

var certRegenerateCmd = &cobra.Command{
	Use:   "regenerate",
	Short: "Generate a new certificate (paired devices must pair again)",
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

		publicHost := cfg.Server.PublicHost
		autoIP := ""
		if publicHost == "" && cfg.Network.PublicIP.Enabled {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			ip, detectErr := netmon.DetectPublicIPFromConfig(ctx, cfg.Network.PublicIP)
			cancel()
			if detectErr != nil {
				fmt.Fprintf(os.Stderr, "warning: public IP auto-detection failed: %v\n", detectErr)
			} else {
				autoIP = ip
			}
		}

		extraHosts := []string{mdnsHost}
		if autoIP != "" {
			extraHosts = append(extraHosts, autoIP)
		}
		_, _, fingerprint, err := store.RegenerateCert(publicHost, extraHosts...)
		if err != nil {
			return err
		}
		fmt.Printf("New TLS fingerprint: %s\n", fingerprint)
		fmt.Println("Restart the service and pair every device again:")
		fmt.Println("  sudo systemctl restart beholder")
		fmt.Println("  sudo beholder pair --config /etc/beholder/beholder.yaml --device phone --rotate")
		return nil
	},
}

func init() {
	certCmd.AddCommand(certInfoCmd, certRegenerateCmd)
	rootCmd.AddCommand(certCmd)
}
