// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"beholder-core/beholder/internal/buildinfo"
	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/metrics"
	"beholder-core/beholder/internal/state"
)

type Server struct {
	cfg        config.ServerConfig
	log        *slog.Logger
	store      *state.Store
	serverInfo metrics.ServerInfo

	current atomic.Pointer[metrics.Snapshot]
	hub     *hub
	limiter *limiter

	infoMu        sync.RWMutex
	infoExtra     func() any
	dockerLogs    func(ctx context.Context, id string, tail int) (string, error)
	dockerAction  func(ctx context.Context, id, action string) error
	serviceAction func(ctx context.Context, name, action string) error
	serviceLogs   func(ctx context.Context, name string, lines int) (string, error)
	actions       config.ActionsConfig
	auditPath     string

	allowed      []*net.IPNet
	authFailures *authGuard
	startedAt    time.Time

	httpServer *http.Server
}

func New(cfg config.ServerConfig, log *slog.Logger, store *state.Store, serverInfo metrics.ServerInfo) *Server {
	return &Server{
		cfg:          cfg,
		log:          log,
		store:        store,
		serverInfo:   serverInfo,
		hub:          newHub(),
		limiter:      newLimiter(cfg.RateLimitRPS),
		allowed:      parseAllowedIPs(cfg.AllowedIPs),
		authFailures: newAuthGuard(),
		startedAt:    time.Now(),
	}
}

// Publish stores the newest snapshot and pushes it to every WebSocket client.
func (s *Server) Publish(snapshot metrics.Snapshot) {
	s.current.Store(&snapshot)
	data, err := json.Marshal(snapshot)
	if err != nil {
		s.log.Error("marshal snapshot", "err", err)
		return
	}
	s.hub.broadcast(data)
}

func (s *Server) Current() *metrics.Snapshot { return s.current.Load() }

// SetInfoExtra attaches an optional provider whose value is included in
// /api/v1/info under the "network" key.
func (s *Server) SetInfoExtra(provider func() any) {
	s.infoMu.Lock()
	s.infoExtra = provider
	s.infoMu.Unlock()
}

// SetDockerLogs wires the on-demand Docker log fetcher used by
// /api/v1/docker/{id}/logs.
func (s *Server) SetDockerLogs(provider func(ctx context.Context, id string, tail int) (string, error)) {
	s.infoMu.Lock()
	s.dockerLogs = provider
	s.infoMu.Unlock()
}

func (s *Server) SetActions(cfg config.ActionsConfig) {
	s.infoMu.Lock()
	s.actions = cfg
	s.infoMu.Unlock()
}

func (s *Server) SetDockerAction(provider func(ctx context.Context, id, action string) error) {
	s.infoMu.Lock()
	s.dockerAction = provider
	s.infoMu.Unlock()
}

func (s *Server) SetServiceActions(
	action func(ctx context.Context, name, action string) error,
	logs func(ctx context.Context, name string, lines int) (string, error),
) {
	s.infoMu.Lock()
	s.serviceAction = action
	s.serviceLogs = logs
	s.infoMu.Unlock()
}

func (s *Server) SetAuditLog(path string) {
	s.infoMu.Lock()
	s.auditPath = path
	s.infoMu.Unlock()
}

func (s *Server) handleDocker(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/docker/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "use /api/v1/docker/{id}/{logs|start|stop|restart}")
		return
	}
	id, operation := parts[0], parts[1]

	if operation == "logs" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		tail := 100
		if raw := r.URL.Query().Get("tail"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				tail = parsed
			}
		}

		s.infoMu.RLock()
		provider := s.dockerLogs
		s.infoMu.RUnlock()
		if provider == nil {
			writeError(w, http.StatusServiceUnavailable, "docker logs unavailable")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		logs, err := provider(ctx, id, tail)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":   id,
			"tail": tail,
			"logs": logs,
		})
		return
	}

	if operation == "start" || operation == "stop" || operation == "restart" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.infoMu.RLock()
		enabled := s.actions.Enabled
		allowed := targetAllowed(id, s.actions.AllowedContainers)
		provider := s.dockerAction
		s.infoMu.RUnlock()
		if !enabled {
			s.audit(r, "docker."+operation, id, errors.New("actions disabled"))
			writeError(w, http.StatusForbidden, "actions are disabled")
			return
		}
		if !allowed {
			s.audit(r, "docker."+operation, id, errors.New("target not allowed"))
			writeError(w, http.StatusForbidden, "container is not allowed")
			return
		}
		if provider == nil {
			writeError(w, http.StatusServiceUnavailable, "docker actions unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		err := provider(ctx, id, operation)
		s.audit(r, "docker."+operation, id, err)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":     id,
			"action": operation,
			"ok":     true,
		})
		return
	}

	writeError(w, http.StatusNotFound, "unknown docker operation")
}

func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/services/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "use /api/v1/services/{name}/{logs|start|stop|restart}")
		return
	}
	name, operation := parts[0], parts[1]

	s.infoMu.RLock()
	enabled := s.actions.Enabled
	allowed := targetAllowed(name, s.actions.AllowedServices)
	actionProvider := s.serviceAction
	logsProvider := s.serviceLogs
	s.infoMu.RUnlock()

	if operation == "logs" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if logsProvider == nil {
			writeError(w, http.StatusServiceUnavailable, "service logs unavailable")
			return
		}
		lines := 200
		if raw := r.URL.Query().Get("lines"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				lines = parsed
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		logs, err := logsProvider(ctx, name, lines)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"name":  name,
			"lines": lines,
			"logs":  logs,
		})
		return
	}

	if operation == "start" || operation == "stop" || operation == "restart" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !enabled {
			s.audit(r, "service."+operation, name, errors.New("actions disabled"))
			writeError(w, http.StatusForbidden, "actions are disabled")
			return
		}
		if !allowed {
			s.audit(r, "service."+operation, name, errors.New("target not allowed"))
			writeError(w, http.StatusForbidden, "service is not allowed")
			return
		}
		if actionProvider == nil {
			writeError(w, http.StatusServiceUnavailable, "service actions unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		err := actionProvider(ctx, name, operation)
		s.audit(r, "service."+operation, name, err)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"name":   name,
			"action": operation,
			"ok":     true,
		})
		return
	}

	writeError(w, http.StatusNotFound, "unknown service operation")
}

func targetAllowed(target string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, item := range allowed {
		if item == "*" || item == target {
			return true
		}
	}
	return false
}

func (s *Server) audit(r *http.Request, action, target string, actionErr error) {
	s.infoMu.RLock()
	path := s.auditPath
	s.infoMu.RUnlock()
	if path == "" {
		return
	}
	entry := map[string]any{
		"time":    time.Now().UTC().Format(time.RFC3339),
		"ip":      clientIP(r),
		"action":  action,
		"target":  target,
		"success": actionErr == nil,
	}
	if actionErr != nil {
		entry["error"] = actionErr.Error()
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	data = append(data, '\n')

	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		s.log.Warn("audit log write failed", "err", err)
		return
	}
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		s.log.Warn("audit log write failed", "err", err)
	}
}

// Handler returns the fully wired HTTP handler. Exposed separately so it can be
// exercised by tests with httptest.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.handleHealth)
	mux.HandleFunc("/api/v1/info", s.auth(s.handleInfo))
	mux.HandleFunc("/api/v1/metrics", s.auth(s.handleMetrics))
	mux.HandleFunc("/api/v1/stream", s.auth(s.handleStream))
	mux.HandleFunc("/metrics", s.auth(s.handlePrometheus))
	mux.HandleFunc("/api/v1/docker/", s.auth(s.handleDocker))
	mux.HandleFunc("/api/v1/services/", s.auth(s.handleServices))
	return s.rateLimit(mux)
}

func (s *Server) Run(ctx context.Context) error {
	s.httpServer = &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	if s.cfg.TLS.Enabled {
		cert, err := tls.LoadX509KeyPair(s.cfg.TLS.Cert, s.cfg.TLS.Key)
		if err != nil {
			return fmt.Errorf("load TLS certificate: %w", err)
		}
		tlsCfg := &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}
		if s.cfg.TLS.MinVersion == "1.3" {
			tlsCfg.MinVersion = tls.VersionTLS13
		}
		if s.cfg.TLS.ClientCA != "" {
			pool, err := loadCertPool(s.cfg.TLS.ClientCA)
			if err != nil {
				return fmt.Errorf("load client CA: %w", err)
			}
			tlsCfg.ClientCAs = pool
			tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
		}
		s.httpServer.TLSConfig = tlsCfg
	}

	errCh := make(chan error, 1)
	go func() {
		var err error
		if s.cfg.TLS.Enabled {
			err = s.httpServer.ListenAndServeTLS("", "")
		} else {
			s.log.Warn("TLS is disabled: API data and tokens travel in plaintext")
			err = s.httpServer.ListenAndServe()
		}
		errCh <- err
	}()

	s.log.Info("api listening",
		"addr", s.cfg.Listen,
		"tls", s.cfg.TLS.Enabled,
		"server_id", s.serverInfo.ID,
	)

	select {
	case <-ctx.Done():
		s.hub.closeAll()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
			_ = s.httpServer.Close()
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	now := time.Now()
	status := "ok"
	age := -1
	collectorsHealthy := false
	var collectorStatus metrics.CollectorStatus

	if snapshot := s.Current(); snapshot != nil {
		age = int(now.Sub(snapshot.Timestamp).Seconds())
		collectorStatus = snapshot.CollectorStatus
		collectorsHealthy = collectorsOK(snapshot)
		if age > 30 {
			status = "degraded"
		}
	} else {
		status = "degraded"
	}
	if !collectorsHealthy {
		status = "degraded"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                status,
		"name":                  buildinfo.Name,
		"version":               buildinfo.Version,
		"uptime_sec":            int(now.Sub(s.startedAt).Seconds()),
		"clients":               s.hub.count(),
		"max_clients":           s.cfg.MaxClients,
		"last_snapshot_age_sec": age,
		"collectors_ok":         collectorsHealthy,
		"collector_status":      collectorStatus,
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	response := map[string]any{
		"server": s.serverInfo,
		"schema": metrics.SchemaVersion,
		"listen": s.cfg.Listen,
		"tls":    s.cfg.TLS.Enabled,
		"health": map[string]any{
			"uptime_sec":    int(time.Since(s.startedAt).Seconds()),
			"clients":       s.hub.count(),
			"max_clients":   s.cfg.MaxClients,
			"collectors_ok": collectorsOK(s.Current()),
		},
	}
	if snapshot := s.Current(); snapshot != nil {
		response["collector_status"] = snapshot.CollectorStatus
	}
	if tokenInfo, ok := tokenFromContext(r.Context()); ok {
		tokenResponse := map[string]any{
			"id":     tokenInfo.ID,
			"device": tokenInfo.Device,
		}
		if tokenInfo.ExpiresAt != nil {
			tokenResponse["expires_at"] = tokenInfo.ExpiresAt.UTC().Format(time.RFC3339)
		}
		response["token"] = tokenResponse
	}
	s.infoMu.RLock()
	provider := s.infoExtra
	s.infoMu.RUnlock()
	if provider != nil {
		response["network"] = provider()
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	snapshot := s.Current()
	if snapshot == nil {
		writeError(w, http.StatusServiceUnavailable, "first snapshot not ready")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

type tokenContextKey struct{}

func tokenFromContext(ctx context.Context) (state.Token, bool) {
	token, ok := ctx.Value(tokenContextKey{}).(state.Token)
	return token, ok
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if !s.authFailures.allow(ip) {
			writeError(w, http.StatusTooManyRequests, "too many authentication failures")
			return
		}

		token := bearerToken(r)
		if token == "" && r.URL.Path == "/api/v1/stream" {
			// Query tokens are accepted only for WebSocket upgrades, where some
			// clients cannot set headers. REST endpoints require the header.
			token = r.URL.Query().Get("token")
		}
		tokenInfo, ok := s.store.ValidateTokenInfo(token)
		if !ok {
			s.authFailures.fail(ip)
			s.log.Warn("authentication failed", "ip", ip, "path", r.URL.Path)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		s.authFailures.success(ip)
		ctx := context.WithValue(r.Context(), tokenContextKey{}, tokenInfo)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if !s.ipAllowed(ip) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		if r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.limiter.allow(ip) {
			writeError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ipAllowed(ip string) bool {
	if len(s.allowed) == 0 {
		return true
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, block := range s.allowed {
		if block.Contains(parsed) {
			return true
		}
	}
	return false
}

func parseAllowedIPs(values []string) []*net.IPNet {
	var out []*net.IPNet
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if ip := net.ParseIP(value); ip != nil {
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		if _, block, err := net.ParseCIDR(value); err == nil {
			out = append(out, block)
		}
	}
	return out
}

func loadCertPool(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("no PEM certificates found in %s", path)
	}
	return pool, nil
}

func collectorStatusValues(status metrics.CollectorStatus) []string {
	return []string{
		status.Host, status.CPU, status.Memory, status.Disk, status.DiskIO,
		status.Network, status.GPU, status.Docker, status.Processes,
		status.Services, status.Sensors, status.RAID, status.ZFS, status.SMART,
	}
}

func collectorsOK(snapshot *metrics.Snapshot) bool {
	if snapshot == nil {
		return false
	}
	// Optional sources (Docker, GPU, processes, SMART, ...) may be unavailable
	// without making the whole agent unhealthy. Only core metrics degrade health.
	core := []string{
		snapshot.CollectorStatus.Host,
		snapshot.CollectorStatus.CPU,
		snapshot.CollectorStatus.Memory,
		snapshot.CollectorStatus.Disk,
		snapshot.CollectorStatus.Network,
	}
	for _, value := range core {
		if value != metrics.CollectorOK && value != metrics.CollectorDisabled {
			return false
		}
	}
	return true
}

// --- authentication failure guard ---

const (
	authFailureLimit  = 10
	authFailureWindow = 5 * time.Minute
	authBlockDuration = 15 * time.Minute
)

type authState struct {
	failures     int
	windowStart  time.Time
	blockedUntil time.Time
}

type authGuard struct {
	mu sync.Mutex
	m  map[string]*authState
}

func newAuthGuard() *authGuard {
	return &authGuard{m: make(map[string]*authState)}
}

func (g *authGuard) allow(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.m[ip]
	if !ok {
		return true
	}
	if time.Now().Before(state.blockedUntil) {
		return false
	}
	return true
}

func (g *authGuard) fail(ip string) {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.m[ip]
	if !ok || now.Sub(state.windowStart) > authFailureWindow {
		state = &authState{windowStart: now}
		g.m[ip] = state
	}
	state.failures++
	if state.failures >= authFailureLimit {
		state.blockedUntil = now.Add(authBlockDuration)
		state.failures = 0
		state.windowStart = now
	}
	if len(g.m) > 10000 {
		for key, value := range g.m {
			if now.Sub(value.windowStart) > authFailureWindow && now.After(value.blockedUntil) {
				delete(g.m, key)
			}
		}
	}
}

func (g *authGuard) success(ip string) {
	g.mu.Lock()
	delete(g.m, ip)
	g.mu.Unlock()
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// --- rate limiter ---

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu    sync.Mutex
	rate  float64
	burst float64
	m     map[string]*bucket
}

func newLimiter(rate float64) *limiter {
	if rate <= 0 {
		rate = 20
	}
	return &limiter{
		rate:  rate,
		burst: rate * 2,
		m:     make(map[string]*bucket),
	}
}

func (l *limiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	// Keep the map bounded under scanning or many distinct clients.
	if len(l.m) > 10000 {
		for k, b := range l.m {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.m, k)
			}
		}
	}

	b, ok := l.m[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// --- websocket hub ---

type hub struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func newHub() *hub {
	return &hub{subs: make(map[chan []byte]struct{})}
}

func (h *hub) add(max int) (chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if max > 0 && len(h.subs) >= max {
		return nil, false
	}
	ch := make(chan []byte, 4)
	h.subs[ch] = struct{}{}
	return ch, true
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *hub) remove(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *hub) closeAll() {
	h.mu.Lock()
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *hub) broadcast(data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- data:
		default:
			// Slow client: drop this frame rather than blocking collection.
		}
	}
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"},
	})
	if err != nil {
		s.log.Warn("websocket accept failed", "err", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)

	ch, ok := s.hub.add(s.cfg.MaxClients)
	if !ok {
		_ = conn.Close(websocket.StatusTryAgainLater, "too many clients")
		return
	}
	defer s.hub.remove(ch)

	ctx := r.Context()

	hello, _ := json.Marshal(map[string]any{
		"type":   "hello",
		"schema": metrics.SchemaVersion,
		"server": s.serverInfo,
	})
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		return
	}
	// Send the current snapshot immediately so a freshly connected app does not
	// wait a full collection interval for its first data.
	if snapshot := s.Current(); snapshot != nil {
		if data, err := json.Marshal(snapshot); err == nil {
			if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
				return
			}
		}
	}

	readErr := make(chan error, 1)
	go func() {
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				readErr <- err
				return
			}
		}
	}()

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-readErr:
			return
		case <-ping.C:
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
		case data, ok := <-ch:
			if !ok {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(writeCtx, websocket.MessageText, data)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (s *Server) String() string {
	return fmt.Sprintf("beholder api %s", s.cfg.Listen)
}
