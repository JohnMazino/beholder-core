// SPDX-License-Identifier: MIT

package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/metrics"
)

func TestTelegramAlertTransitions(t *testing.T) {
	var mu sync.Mutex
	var messages []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		messages = append(messages, payload.Text)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer ts.Close()

	n := New(
		config.NotificationsConfig{
			Enabled:  true,
			MinLevel: "warn",
			Cooldown: config.Duration(time.Hour),
			Telegram: config.TelegramConfig{BotToken: "token", ChatID: "chat"},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		filepath.Join(t.TempDir(), "notify.json"),
	)
	n.baseURL = ts.URL
	n.client = ts.Client()

	critical := metrics.Snapshot{
		Server: metrics.ServerInfo{Name: "test-host"},
		Alerts: []metrics.Alert{
			{Level: metrics.StatusCritical, Metric: "cpu", Message: "CPU 95%"},
		},
	}

	n.Handle(context.Background(), critical)
	// Same metric and level with a changed value must not produce a resolve
	// and a new alert on every metrics tick.
	critical.Alerts[0].Message = "CPU 96%"
	n.Handle(context.Background(), critical)

	mu.Lock()
	got := len(messages)
	first := ""
	if got > 0 {
		first = messages[0]
	}
	mu.Unlock()
	if got != 1 {
		t.Fatalf("sent %d messages, want 1", got)
	}
	if !strings.Contains(first, "Critical") || !strings.Contains(first, "test-host") {
		t.Fatalf("unexpected message: %q", first)
	}

	n.Handle(context.Background(), metrics.Snapshot{
		Server: metrics.ServerInfo{Name: "test-host"},
	})

	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 2 {
		t.Fatalf("sent %d messages after resolve, want 2", len(messages))
	}
	if !strings.Contains(messages[1], "Resolved") {
		t.Fatalf("unexpected resolve message: %q", messages[1])
	}
	if !strings.Contains(messages[1], "CPU 96%") {
		t.Fatalf("resolve message should use the latest value: %q", messages[1])
	}
}

func TestMinLevelFiltersWarnings(t *testing.T) {
	n := New(
		config.NotificationsConfig{
			Enabled:  true,
			MinLevel: "critical",
			Cooldown: config.Duration(time.Hour),
			Telegram: config.TelegramConfig{BotToken: "token", ChatID: "chat"},
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"",
	)

	n.Handle(context.Background(), metrics.Snapshot{
		Alerts: []metrics.Alert{
			{Level: metrics.StatusWarn, Metric: "cpu", Message: "CPU high"},
		},
	})

	if len(n.active) != 1 {
		t.Fatalf("active alerts = %d, want 1", len(n.active))
	}
	if len(n.lastSent) != 0 {
		t.Fatalf("warn alert should not be sent at critical min level")
	}
}
