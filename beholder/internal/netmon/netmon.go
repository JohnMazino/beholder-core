// SPDX-License-Identifier: MIT

package netmon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"

	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/naming"
)

type Options struct {
	Config      config.NetworkConfig
	Logger      *slog.Logger
	ServerID    string
	ServerName  string
	Port        int
	TLS         bool
	Fingerprint string // full colon-separated fingerprint, may be empty
	MDNSHost    string

	// InitialPublicIP avoids an immediate duplicate lookup when the caller
	// already detected the public IP before starting the manager.
	InitialPublicIP string
	// AutoHost is true when the QR/certificate address is auto-detected from
	// the public IP (server.public_host is empty and DDNS is not the host).
	AutoHost bool
}

type Status struct {
	PublicIP       string    `json:"public_ip,omitempty"`
	PublicIPError  string    `json:"public_ip_error,omitempty"`
	DDNSEnabled    bool      `json:"ddns_enabled"`
	DDNSLastIP     string    `json:"ddns_last_ip,omitempty"`
	DDNSLastUpdate time.Time `json:"ddns_last_update,omitempty"`
	DDNSError      string    `json:"ddns_error,omitempty"`
	DDNSVerified   bool      `json:"ddns_verified"`
	MDNSEnabled    bool      `json:"mdns_enabled"`
	MDNSName       string    `json:"mdns_name,omitempty"`
	MDNSError      string    `json:"mdns_error,omitempty"`
	LocalIPs       []string  `json:"local_ips"`
}

type Manager struct {
	opts Options
	log  *slog.Logger

	mu      sync.RWMutex
	status  Status
	lastIPs []string
	mdns    *zeroconf.Server
}

// httpClient is shared by one-shot detection and the background manager.
var httpClient = &http.Client{Timeout: 10 * time.Second}

func New(opts Options) *Manager {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		opts: opts,
		log:  logger,
		status: Status{
			PublicIP:    opts.InitialPublicIP,
			DDNSEnabled: opts.Config.DDNS.Enabled,
			MDNSEnabled: opts.Config.MDNS.Enabled,
			MDNSName:    opts.MDNSHost,
		},
	}
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.status
	out.LocalIPs = append([]string(nil), m.status.LocalIPs...)
	return out
}

// Run starts the background workers and blocks until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup

	if m.opts.Config.MDNS.Enabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.mdnsLoop(ctx)
		}()
	}
	if m.opts.Config.PublicIP.Enabled || m.opts.Config.DDNS.Enabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.ipLoop(ctx)
		}()
	}

	<-ctx.Done()
	m.stopMDNS()
	wg.Wait()
}

func (m *Manager) mdnsLoop(ctx context.Context) {
	interval := m.opts.Config.MDNS.Interval.Std()
	if interval <= 0 {
		interval = time.Minute
	}

	m.registerMDNS()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ips := localIPv4s()
			m.mu.RLock()
			changed := !equalStrings(ips, m.lastIPs)
			missing := m.mdns == nil
			m.mu.RUnlock()
			if changed || missing {
				m.registerMDNS()
			}
		}
	}
}

func (m *Manager) registerMDNS() {
	ips := localIPv4s()
	if len(ips) == 0 {
		m.setMDNSError("no local IPv4 addresses")
		return
	}

	m.stopMDNS()

	host := strings.TrimSuffix(m.opts.MDNSHost, ".local")
	if host == "" {
		m.setMDNSError("empty mDNS host")
		return
	}

	text := []string{
		"sid=" + m.opts.ServerID,
		"name=" + m.opts.ServerName,
		"schema=1",
	}
	if m.opts.TLS {
		text = append(text, "tls=1")
	} else {
		text = append(text, "tls=0")
	}
	if fp := compactFingerprint(m.opts.Fingerprint); fp != "" {
		text = append(text, "fp="+fp)
	}

	server, err := zeroconf.RegisterProxy(
		m.opts.ServerID,
		m.opts.Config.MDNS.Service,
		"local.",
		m.opts.Port,
		host,
		ips,
		text,
		nil,
	)
	if err != nil {
		m.setMDNSError(err.Error())
		m.log.Warn("mdns registration failed", "err", err)
		return
	}

	m.mu.Lock()
	m.mdns = server
	m.lastIPs = append([]string(nil), ips...)
	m.status.MDNSError = ""
	m.status.LocalIPs = append([]string(nil), ips...)
	m.mu.Unlock()

	m.log.Info("mdns registered", "host", m.opts.MDNSHost, "ips", ips)
}

func (m *Manager) stopMDNS() {
	m.mu.Lock()
	server := m.mdns
	m.mdns = nil
	m.mu.Unlock()
	if server != nil {
		server.Shutdown()
	}
}

func (m *Manager) setMDNSError(msg string) {
	m.mu.Lock()
	m.status.MDNSError = msg
	m.status.LocalIPs = localIPv4s()
	m.mu.Unlock()
}

func (m *Manager) ipLoop(ctx context.Context) {
	interval := m.opts.Config.PublicIP.Interval.Std()
	if d := m.opts.Config.DDNS.Interval.Std(); d > 0 && (interval <= 0 || d < interval) {
		interval = d
	}
	if interval <= 0 {
		interval = 5 * time.Minute
	}

	// If the caller already detected the IP and DDNS is off, there is nothing
	// to refresh immediately; the ticker will keep monitoring for changes.
	backoff := 15 * time.Second
	delay := interval
	if m.opts.InitialPublicIP == "" || m.opts.Config.DDNS.Enabled {
		if err := m.refreshPublicIP(ctx); err != nil {
			delay = backoff
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := m.refreshPublicIP(ctx); err != nil {
				if backoff < interval {
					backoff *= 2
					if backoff > interval {
						backoff = interval
					}
				}
				delay = backoff
			} else {
				backoff = 15 * time.Second
				delay = interval
			}
			timer.Reset(delay)
		}
	}
}

func (m *Manager) refreshPublicIP(ctx context.Context) error {
	if !m.opts.Config.PublicIP.Enabled && !m.opts.Config.DDNS.Enabled {
		return nil
	}

	ip, err := m.fetchPublicIP(ctx)
	if err != nil {
		m.mu.Lock()
		m.status.PublicIPError = err.Error()
		m.mu.Unlock()
		m.log.Warn("public IP detection failed", "err", err)
		return err
	}

	m.mu.Lock()
	oldIP := m.status.PublicIP
	changed := oldIP != ip
	m.status.PublicIP = ip
	m.status.PublicIPError = ""
	lastDDNSIP := m.status.DDNSLastIP
	m.mu.Unlock()

	if changed {
		m.log.Info("public IP detected", "ip", ip)
		if oldIP != "" && m.opts.AutoHost && !m.opts.Config.DDNS.Enabled {
			m.log.Warn("public IP changed; the pairing QR still contains the old IP. Re-run 'beholder pair' or enable DDNS",
				"old_ip", oldIP, "new_ip", ip)
		}
	}

	if !m.opts.Config.DDNS.Enabled {
		return nil
	}
	if ip == lastDDNSIP {
		return nil
	}
	if err := m.updateDDNS(ctx, ip); err != nil {
		m.mu.Lock()
		m.status.DDNSError = err.Error()
		m.status.DDNSVerified = false
		m.mu.Unlock()
		m.log.Warn("ddns update failed", "err", err)
		return err
	}

	verified := true
	if m.opts.Config.DDNS.Verify && m.opts.Config.DDNS.Hostname != "" {
		if err := verifyDNS(ctx, m.opts.Config.DDNS.Hostname, ip); err != nil {
			verified = false
			m.log.Warn("ddns verification failed; DNS may still be propagating",
				"host", m.opts.Config.DDNS.Hostname, "err", err)
		}
	}

	m.mu.Lock()
	m.status.DDNSLastIP = ip
	m.status.DDNSLastUpdate = time.Now().UTC()
	m.status.DDNSError = ""
	m.status.DDNSVerified = verified
	m.mu.Unlock()
	m.log.Info("ddns updated", "ip", ip, "verified", verified)
	return nil
}

func verifyDNS(ctx context.Context, hostname, ip string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	addrs, err := net.DefaultResolver.LookupHost(ctx, hostname)
	if err != nil {
		return err
	}
	want := net.ParseIP(ip)
	for _, addr := range addrs {
		if parsed := net.ParseIP(addr); parsed != nil && parsed.Equal(want) {
			return nil
		}
	}
	return fmt.Errorf("DNS for %s does not contain %s", hostname, ip)
}

func (m *Manager) fetchPublicIP(ctx context.Context) (string, error) {
	return DetectPublicIPFromConfig(ctx, m.opts.Config.PublicIP)
}

func (m *Manager) updateDDNS(ctx context.Context, ip string) error {
	return UpdateDDNS(ctx, m.opts.Config.DDNS, ip)
}

// DetectPublicIPFromConfig tries the primary URL and then the fallbacks.
func DetectPublicIPFromConfig(ctx context.Context, cfg config.PublicIPConfig) (string, error) {
	urls := append([]string{cfg.URL}, cfg.FallbackURLs...)
	var lastErr error
	for _, rawURL := range urls {
		if strings.TrimSpace(rawURL) == "" {
			continue
		}
		ip, err := DetectPublicIP(ctx, rawURL)
		if err == nil {
			return ip, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no public IP URLs configured")
	}
	return "", lastErr
}

// DetectPublicIP asks a plain-text IP service for the current public address.
// Only globally routable addresses are accepted.
func DetectPublicIP(ctx context.Context, rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("public IP URL is empty")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", sanitizeURLError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("public IP service returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(body))
	if !IsPublicIP(value) {
		return "", fmt.Errorf("public IP service returned non-public address %q", truncate(value, 40))
	}
	return net.ParseIP(value).String(), nil
}

// UpdateDDNSOnce sends the detected IP to a provider update URL using GET.
func UpdateDDNSOnce(ctx context.Context, template, ip string) error {
	return UpdateDDNS(ctx, config.DDNSConfig{UpdateURL: template, Method: "GET"}, ip)
}

// UpdateDDNS sends the detected IP to a provider update URL. It supports GET
// and POST, custom headers, and both {ip} substitution and ?ip= appending.
func UpdateDDNS(ctx context.Context, cfg config.DDNSConfig, ip string) error {
	template := strings.TrimSpace(cfg.UpdateURL)
	if template == "" {
		return errors.New("ddns update URL is empty")
	}
	method := strings.ToUpper(cfg.Method)
	if method == "" {
		method = http.MethodGet
	}

	updateURL := template
	if strings.Contains(template, "{ip}") {
		updateURL = strings.ReplaceAll(template, "{ip}", url.QueryEscape(ip))
	} else if method == http.MethodGet {
		parsed, err := url.Parse(template)
		if err != nil {
			return fmt.Errorf("parse update URL: %w", err)
		}
		query := parsed.Query()
		query.Set("ip", ip)
		parsed.RawQuery = query.Encode()
		updateURL = parsed.String()
	}

	var body io.Reader
	if method == http.MethodPost {
		form := url.Values{}
		form.Set("ip", ip)
		body = strings.NewReader(form.Encode())
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, updateURL, body)
	if err != nil {
		return fmt.Errorf("build DDNS request: %w", err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for key, value := range cfg.Headers {
		req.Header.Set(key, value)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return sanitizeURLError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("DDNS service returned %s", resp.Status)
	}
	return nil
}

// IsCGNAT reports whether value is in the 100.64.0.0/10 carrier-grade NAT range.
func IsCGNAT(value string) bool {
	ip := net.ParseIP(strings.TrimSpace(value)).To4()
	if ip == nil {
		return false
	}
	_, block, err := net.ParseCIDR("100.64.0.0/10")
	if err != nil {
		return false
	}
	return block.Contains(ip)
}

// IsPublicIP reports whether value is a globally routable IP address.
func IsPublicIP(value string) bool {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return false
	}
	return !ip.IsPrivate() &&
		!ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() &&
		!ip.IsMulticast() &&
		!ip.IsUnspecified()
}

// MDNSHost is kept here for callers that already depend on netmon.
func MDNSHost(serverID string) string { return naming.MDNSHost(serverID) }

func localIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var preferred, fallback []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		virtual := isVirtualInterface(iface.Name)
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil {
				continue
			}
			if virtual {
				fallback = append(fallback, v4.String())
			} else {
				preferred = append(preferred, v4.String())
			}
		}
	}

	out := preferred
	if len(out) == 0 {
		out = fallback
	}
	sort.Strings(out)
	return dedupe(out)
}

func isVirtualInterface(name string) bool {
	prefixes := []string{
		"lo", "tun", "tap", "wg", "docker", "br-", "veth", "virbr",
		"tailscale", "zt", "podman", "cni", "flannel", "kube", "vnet",
	}
	lower := strings.ToLower(name)
	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func compactFingerprint(fp string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(fp), ":", ""))
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func dedupe(values []string) []string {
	if len(values) < 2 {
		return values
	}
	out := values[:0]
	var prev string
	for i, value := range values {
		if i == 0 || value != prev {
			out = append(out, value)
		}
		prev = value
	}
	return out
}

func sanitizeURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s: %v", urlErr.Op, urlErr.Err)
	}
	return err
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}
