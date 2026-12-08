// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/spf13/cobra"

	"beholder-core/beholder/internal/netmon"
	"beholder-core/beholder/internal/pairing"
)

var (
	pairDevice string
	pairPNG    string
	pairRotate bool
	pairECC    string
	pairTTL    time.Duration
)

var pairCmd = &cobra.Command{
	Use:   "pair",
	Short: "Create a device token and print a compact pairing QR code",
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

		host := cfg.Server.PublicHost
		hostSource := "config"
		autoIP := ""
		useMDNS := false

		if host == "" {
			if cfg.Network.PublicIP.Enabled {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				ip, detectErr := netmon.DetectPublicIPFromConfig(ctx, cfg.Network.PublicIP)
				cancel()
				if detectErr != nil {
					fmt.Fprintf(os.Stderr, "warning: public IP auto-detection failed: %v\n", detectErr)
				} else {
					autoIP = ip
					host = ip
					hostSource = "auto"
					if netmon.IsCGNAT(ip) {
						fmt.Fprintln(os.Stderr,
							"warning: detected public IP is in the CGNAT range; inbound connections will not work without a relay")
					}
				}
			}
			if host == "" {
				if cfg.Network.MDNS.Enabled {
					host = mdnsHost
					useMDNS = true
					hostSource = "mdns"
				} else {
					host = detectHost()
					hostSource = "lan"
					fmt.Fprintf(os.Stderr,
						"warning: server.public_host is empty, public IP detection is disabled, and mDNS is disabled; using LAN address %s\n",
						host)
				}
			}
		}

		if cfg.Network.DDNS.Enabled {
			switch {
			case hostSource == "config" && net.ParseIP(host) != nil:
				fmt.Fprintln(os.Stderr,
					"warning: DDNS is enabled, but server.public_host is an IP; set it to your stable DDNS hostname")
			case hostSource != "config":
				fmt.Fprintln(os.Stderr,
					"warning: DDNS is enabled, but server.public_host is empty; set it to your DDNS hostname to use DDNS")
			default:
				// Make sure the DDNS record is current before printing the QR.
				ip := autoIP
				if ip == "" {
					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
					ip, _ = netmon.DetectPublicIPFromConfig(ctx, cfg.Network.PublicIP)
					cancel()
				}
				if ip != "" {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					err := netmon.UpdateDDNSOnce(ctx, cfg.Network.DDNS.UpdateURL, ip)
					cancel()
					if err != nil {
						fmt.Fprintf(os.Stderr, "warning: DDNS update failed: %v\n", err)
					} else {
						fmt.Fprintf(os.Stderr, "DDNS updated to %s\n", ip)
					}
				} else {
					fmt.Fprintln(os.Stderr, "warning: DDNS update skipped: public IP could not be detected")
				}
			}
		}

		certHost := cfg.Server.PublicHost
		extraHosts := []string{mdnsHost}
		if certHost == "" && autoIP != "" {
			extraHosts = append(extraHosts, autoIP)
		}
		_, _, fingerprint, err := store.EnsureCert(certHost, extraHosts...)
		if err != nil {
			return fmt.Errorf("prepare TLS: %w", err)
		}
		if !store.CertCovers(append([]string{certHost}, extraHosts...)...) {
			fmt.Fprintln(os.Stderr,
				"warning: the current certificate does not cover this host; restart the service (it will regenerate the certificate) and re-run pair, or run 'beholder cert regenerate'")
		}

		if pairRotate {
			if err := store.RevokeAllTokens(); err != nil {
				return err
			}
			fmt.Println("Revoked all existing device tokens.")
		}

		device := pairDevice
		if device == "" {
			device = "device"
		}
		token, err := store.AddTokenWithTTL(device, pairTTL)
		if err != nil {
			return err
		}
		rawToken, err := base64.RawURLEncoding.DecodeString(token.Token)
		if err != nil {
			return fmt.Errorf("decode token: %w", err)
		}

		fingerprintBytes, err := hex.DecodeString(strings.ReplaceAll(fingerprint, ":", ""))
		if err != nil || len(fingerprintBytes) < 16 {
			return fmt.Errorf("decode certificate fingerprint: %w", err)
		}

		linkHost := host
		if useMDNS {
			// The app derives the same beholder-<server-id>.local name from
			// the server ID, so there is no need to store it in the QR.
			linkHost = ""
		}
		link := pairing.Link{
			Host:        linkHost,
			Port:        listenPort(cfg.Server.Listen),
			ServerID:    identity.ID,
			Token:       rawToken,
			Fingerprint: fingerprintBytes[:16],
		}
		payload, err := link.Encode()
		if err != nil {
			return err
		}

		fmt.Println("Pairing payload:")
		fmt.Println(payload)
		fmt.Println()
		fmt.Printf("Server: %s:%d (%s)\n", host, link.Port, hostSource)
		fmt.Printf("Server ID: %s\n", link.ServerID)
		fmt.Printf("Token ID: %s\n", token.ID)
		if token.ExpiresAt != nil {
			fmt.Printf("Token expires: %s\n", token.ExpiresAt.Local().Format("2006-01-02 15:04"))
		}
		fmt.Printf("mDNS name: %s\n", mdnsHost)
		fmt.Printf("TLS fingerprint: %s\n", fingerprint)
		fmt.Println("The app may find the server via mDNS (_beholder._tcp, sid) or connect")
		fmt.Println("to the host above. The payload contains the token and first 128 bits")
		fmt.Println("of the certificate fingerprint.")
		fmt.Println()

		level := recoveryLevel(pairECC)
		if ascii, err := link.ASCIIWith(level); err == nil {
			fmt.Println(ascii)
		}

		if pairPNG != "" {
			data, err := link.PNGWith(512, level)
			if err != nil {
				return err
			}
			if err := os.WriteFile(pairPNG, data, 0o644); err != nil {
				return err
			}
			fmt.Printf("QR code saved to %s\n", pairPNG)
		}
		return nil
	},
}

func detectHost() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "127.0.0.1"
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return "127.0.0.1"
}

func listenPort(listen string) int {
	_, portStr, err := net.SplitHostPort(listen)
	if err != nil {
		return 8787
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return 8787
	}
	return port
}

func recoveryLevel(name string) qrcode.RecoveryLevel {
	switch strings.ToLower(name) {
	case "low", "l":
		return qrcode.Low
	case "high", "h":
		return qrcode.High
	case "highest", "max":
		return qrcode.Highest
	default:
		return qrcode.Medium
	}
}

func init() {
	pairCmd.Flags().StringVar(&pairDevice, "device", "", "device name to attach to the new token")
	pairCmd.Flags().StringVar(&pairPNG, "png", "", "write the QR code to this PNG file")
	pairCmd.Flags().StringVar(&pairECC, "ecc", "medium", "QR error correction: low, medium, high, highest")
	pairCmd.Flags().DurationVar(&pairTTL, "ttl", 0, "token lifetime, e.g. 720h (0 = never expires)")
	pairCmd.Flags().BoolVar(&pairRotate, "rotate", false, "revoke all existing device tokens first")
	rootCmd.AddCommand(pairCmd)
}
