// SPDX-License-Identifier: MIT

// Package notify sends alert transitions to external providers.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"beholder-core/beholder/internal/config"
	"beholder-core/beholder/internal/metrics"
)

type activeAlert struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

type persistedState struct {
	Active   map[string]activeAlert `json:"active"`
	LastSent map[string]time.Time   `json:"last_sent"`
}

// Notifier tracks alert transitions and sends them to Telegram.
type Notifier struct {
	cfg     config.NotificationsConfig
	log     *slog.Logger
	path    string
	client  *http.Client
	baseURL string
	queue   chan metrics.Snapshot

	mu       sync.Mutex
	active   map[string]activeAlert
	lastSent map[string]time.Time
}

func New(cfg config.NotificationsConfig, log *slog.Logger, path string) *Notifier {
	n := &Notifier{
		cfg:      cfg,
		log:      log,
		path:     path,
		client:   &http.Client{Timeout: 15 * time.Second},
		baseURL:  "https://api.telegram.org",
		queue:    make(chan metrics.Snapshot, 16),
		active:   map[string]activeAlert{},
		lastSent: map[string]time.Time{},
	}
	n.load()
	if cfg.Enabled && (cfg.Telegram.BotToken == "" || cfg.Telegram.ChatID == "") {
		n.log.Warn("notifications enabled but telegram.bot_token/chat_id is empty")
	}
	return n
}

// Offer queues a snapshot without blocking the collector.
func (n *Notifier) Offer(snapshot metrics.Snapshot) {
	if !n.cfg.Enabled || !n.telegramConfigured() {
		return
	}
	select {
	case n.queue <- snapshot:
	default:
		n.log.Debug("notification queue is full; dropping snapshot")
	}
}

// Run processes queued snapshots until the context is cancelled.
func (n *Notifier) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case snapshot := <-n.queue:
			n.Handle(ctx, snapshot)
		}
	}
}

// Handle compares the snapshot alerts with the previous state and sends
// transitions. It is exported for tests and the notify test command.
func (n *Notifier) Handle(ctx context.Context, snapshot metrics.Snapshot) {
	n.mu.Lock()
	defer n.mu.Unlock()

	current := make(map[string]metrics.Alert, len(snapshot.Alerts))
	for _, alert := range snapshot.Alerts {
		current[alert.Metric] = alert
	}

	now := time.Now()
	changed := false

	for metric, prev := range n.active {
		alert, ok := current[metric]
		if ok && alert.Level == prev.Level {
			// The value inside the message changes every tick; only a level
			// change is a real transition.
			continue
		}
		if levelAtLeast(prev.Level, n.cfg.MinLevel) {
			n.send(ctx, fmt.Sprintf("✅ Resolved: %s", prev.Message))
		}
		delete(n.active, metric)
		delete(n.lastSent, metric)
		changed = true
	}

	for metric, alert := range current {
		prev, exists := n.active[metric]
		if exists && prev.Level == alert.Level {
			if prev.Message != alert.Message {
				n.active[metric] = activeAlert{
					Level:   alert.Level,
					Message: alert.Message,
				}
				changed = true
			}
			last := n.lastSent[metric]
			if last.IsZero() || now.Sub(last) >= n.cfg.Cooldown.Std() {
				if levelAtLeast(alert.Level, n.cfg.MinLevel) {
					n.send(ctx, formatAlert(snapshot.Server.Name, alert))
					n.lastSent[metric] = now
					changed = true
				}
			}
			continue
		}

		if levelAtLeast(alert.Level, n.cfg.MinLevel) {
			n.send(ctx, formatAlert(snapshot.Server.Name, alert))
			n.lastSent[metric] = now
		}
		n.active[metric] = activeAlert{Level: alert.Level, Message: alert.Message}
		changed = true
	}

	if changed {
		n.persist()
	}
}

// SendTest sends a single test message.
func (n *Notifier) SendTest(ctx context.Context) error {
	if !n.cfg.Enabled {
		return fmt.Errorf("notifications are disabled")
	}
	if !n.telegramConfigured() {
		return fmt.Errorf("telegram.bot_token and telegram.chat_id are required")
	}
	return n.send(ctx, "✅ Beholder: test notification")
}

func (n *Notifier) telegramConfigured() bool {
	return strings.TrimSpace(n.cfg.Telegram.BotToken) != "" &&
		strings.TrimSpace(n.cfg.Telegram.ChatID) != ""
}

func (n *Notifier) send(ctx context.Context, text string) error {
	if !n.telegramConfigured() {
		return fmt.Errorf("telegram is not configured")
	}
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  n.cfg.Telegram.ChatID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/bot%s/sendMessage", n.baseURL, n.cfg.Telegram.BotToken)
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		url,
		bytes.NewReader(payload),
	)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	response, err := n.client.Do(req)
	if err != nil {
		n.log.Warn("telegram notification failed", "err", err)
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		n.log.Warn(
			"telegram notification rejected",
			"status", response.StatusCode,
			"body", strings.TrimSpace(string(body)),
		)
		return fmt.Errorf("telegram returned HTTP %d", response.StatusCode)
	}
	return nil
}

func formatAlert(server string, alert metrics.Alert) string {
	icon := "🟠"
	level := "Warning"
	if alert.Level == metrics.StatusCritical {
		icon = "🔴"
		level = "Critical"
	}
	if strings.TrimSpace(server) == "" {
		server = "server"
	}
	return fmt.Sprintf("%s %s\n%s\n%s", icon, level, server, alert.Message)
}

func levelAtLeast(level, min string) bool {
	rank := map[string]int{"warn": 1, "critical": 2}
	return rank[level] >= rank[min]
}

func (n *Notifier) load() {
	if n.path == "" {
		return
	}
	data, err := os.ReadFile(n.path)
	if err != nil {
		return
	}
	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return
	}
	if state.Active != nil {
		n.active = state.Active
	}
	if state.LastSent != nil {
		n.lastSent = state.LastSent
	}
}

func (n *Notifier) persist() {
	if n.path == "" {
		return
	}
	data, err := json.MarshalIndent(
		persistedState{Active: n.active, LastSent: n.lastSent},
		"",
		"  ",
	)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(n.path), 0o700); err != nil {
		return
	}
	tmp := n.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, n.path)
}
