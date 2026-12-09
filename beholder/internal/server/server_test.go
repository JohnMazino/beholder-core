// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/metrics"
	"beholder-core/beholder/internal/state"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()

	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	token, err := store.AddToken("test")
	if err != nil {
		t.Fatalf("add token: %v", err)
	}

	cfg := config.ServerConfig{
		Listen:       "127.0.0.1:0",
		RateLimitRPS: 1000,
		TLS:          config.TLSConfig{Enabled: false},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(cfg, logger, store, metrics.ServerInfo{ID: "srv_test", Name: "test-host", Version: "test"})
	srv.Publish(testSnapshot())
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	return srv, ts, token.Token
}

func testSnapshot() metrics.Snapshot {
	ok := metrics.CollectorStatus{
		Host: metrics.CollectorOK, CPU: metrics.CollectorOK, Memory: metrics.CollectorOK,
		Disk: metrics.CollectorOK, DiskIO: metrics.CollectorOK, Network: metrics.CollectorOK,
		GPU: metrics.CollectorOK, Docker: metrics.CollectorDisabled,
		Processes: metrics.CollectorDisabled, Services: metrics.CollectorDisabled,
		Sensors: metrics.CollectorOK, RAID: metrics.CollectorDisabled,
		ZFS: metrics.CollectorDisabled, SMART: metrics.CollectorDisabled,
	}
	return metrics.Snapshot{
		Schema:          metrics.SchemaVersion,
		Timestamp:       time.Now().UTC(),
		Server:          metrics.ServerInfo{ID: "srv_test", Name: "test-host", Version: "test"},
		Host:            metrics.HostInfo{Hostname: "test-host"},
		CPU:             metrics.CPUInfo{UsagePercent: 12.5},
		Memory:          metrics.MemoryInfo{Used: 1024, Total: 2048, UsedPercent: 50},
		CollectorStatus: ok,
		Status:          metrics.StatusOK,
		Alerts:          []metrics.Alert{},
	}
}

func TestDockerActionEndpoint(t *testing.T) {
	srv, ts, token := newTestServer(t)
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	srv.SetAuditLog(auditPath)
	srv.SetActions(config.ActionsConfig{Enabled: true})

	var mu sync.Mutex
	var calls []string
	srv.SetDockerAction(func(ctx context.Context, id, action string) error {
		mu.Lock()
		calls = append(calls, id+" "+action)
		mu.Unlock()
		return nil
	})

	do := func(method, path string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	resp := do(http.MethodPost, "/api/v1/docker/abc/restart")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restart status = %d, want 200", resp.StatusCode)
	}
	mu.Lock()
	if len(calls) != 1 || calls[0] != "abc restart" {
		t.Fatalf("calls = %#v, want [abc restart]", calls)
	}
	mu.Unlock()

	audit, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(audit), `"action":"docker.restart"`) {
		t.Fatalf("audit log missing action: %s", audit)
	}

	resp = do(http.MethodGet, "/api/v1/docker/abc/restart")
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET action status = %d, want 405", resp.StatusCode)
	}

	srv.SetActions(config.ActionsConfig{Enabled: false})
	resp = do(http.MethodPost, "/api/v1/docker/abc/restart")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled action status = %d, want 403", resp.StatusCode)
	}
}

func TestServiceActionAndLogs(t *testing.T) {
	srv, ts, token := newTestServer(t)
	srv.SetActions(config.ActionsConfig{
		Enabled:         true,
		AllowedServices: []string{"nginx.service"},
	})

	var called string
	srv.SetServiceActions(
		func(ctx context.Context, name, action string) error {
			called = name + " " + action
			return nil
		},
		func(ctx context.Context, name string, lines int) (string, error) {
			return "journal for " + name, nil
		},
	)

	req, _ := http.NewRequest(
		http.MethodPost,
		ts.URL+"/api/v1/services/nginx.service/restart",
		nil,
	)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("service action: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("service action status = %d, want 200", resp.StatusCode)
	}
	if called != "nginx.service restart" {
		t.Fatalf("called = %q", called)
	}

	req, _ = http.NewRequest(
		http.MethodGet,
		ts.URL+"/api/v1/services/nginx.service/logs?lines=10",
		nil,
	)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("service logs: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("service logs status = %d, want 200", resp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if payload["logs"] != "journal for nginx.service" {
		t.Fatalf("logs = %v", payload["logs"])
	}

	req, _ = http.NewRequest(
		http.MethodPost,
		ts.URL+"/api/v1/services/other.service/restart",
		nil,
	)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("forbidden service action: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("forbidden service status = %d, want 403", resp.StatusCode)
	}
}

func TestInfoIncludesTokenMetadata(t *testing.T) {
	_, ts, token := newTestServer(t)

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/info", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("info request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("info status = %d, want 200", resp.StatusCode)
	}

	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	tokenInfo, ok := payload["token"].(map[string]any)
	if !ok {
		t.Fatalf("token metadata missing: %#v", payload["token"])
	}
	if tokenInfo["device"] != "test" {
		t.Fatalf("token device = %v, want test", tokenInfo["device"])
	}
	if _, exists := tokenInfo["expires_at"]; exists {
		t.Fatalf("unexpected expiry for non-expiring token: %v", tokenInfo["expires_at"])
	}
}

func TestHealthAndAuth(t *testing.T) {
	_, ts, token := newTestServer(t)

	resp, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/v1/metrics")
	if err != nil {
		t.Fatalf("metrics request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("metrics without token = %d, want 401", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authorized metrics request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorized metrics status = %d, want 200", resp.StatusCode)
	}

	var snapshot metrics.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snapshot.Server.ID != "srv_test" {
		t.Fatalf("server id = %q, want srv_test", snapshot.Server.ID)
	}
}

func TestPrometheusOutput(t *testing.T) {
	_, ts, token := newTestServer(t)

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("metrics request: %v", err)
	}
	defer resp.Body.Close()
	body := new(strings.Builder)
	if _, err := io.Copy(body, resp.Body); err != nil {
		t.Fatalf("read metrics: %v", err)
	}
	for _, want := range []string{
		"beholder_up{",
		"beholder_cpu_usage_percent",
		"beholder_memory_used_bytes",
		"beholder_collector_ok",
	} {
		if !strings.Contains(body.String(), want) {
			t.Fatalf("prometheus output missing %q", want)
		}
	}
}

func TestHealthIncludesDetails(t *testing.T) {
	_, ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("status = %v", body["status"])
	}
	if _, ok := body["collector_status"]; !ok {
		t.Fatal("health is missing collector_status")
	}
	if _, ok := body["clients"]; !ok {
		t.Fatal("health is missing clients")
	}
}

func TestDockerLogsUnavailableWithoutProvider(t *testing.T) {
	_, ts, token := newTestServer(t)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/docker/abc/logs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("docker logs request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("docker logs status = %d, want 503", resp.StatusCode)
	}
}

func TestInfoIncludesNetworkExtra(t *testing.T) {
	srv, ts, token := newTestServer(t)
	srv.SetInfoExtra(func() any {
		return map[string]string{"mdns_name": "beholder-test.local"}
	})

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/info", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("info request: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		Network struct {
			MDNSName string `json:"mdns_name"`
		} `json:"network"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	if body.Network.MDNSName != "beholder-test.local" {
		t.Fatalf("network.mdns_name = %q", body.Network.MDNSName)
	}
}

func TestWebSocketStream(t *testing.T) {
	srv, ts, token := newTestServer(t)

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/stream"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer conn.CloseNow()

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if !strings.Contains(string(data), `"type":"hello"`) {
		t.Fatalf("first message = %s, want hello", data)
	}

	// The server sends the current snapshot immediately after hello.
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}

	updated := testSnapshot()
	updated.Status = metrics.StatusWarn
	srv.Publish(updated)

	_, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var snapshot metrics.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snapshot.Status != metrics.StatusWarn {
		t.Fatalf("status = %q, want warn", snapshot.Status)
	}
}

func TestWebSocketRejectsMissingToken(t *testing.T) {
	_, ts, _ := newTestServer(t)

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/stream"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, url, nil)
	if err == nil {
		conn.CloseNow()
		t.Fatal("websocket without token unexpectedly connected")
	}
}
