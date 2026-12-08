// SPDX-License-Identifier: MIT

package netmon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"beholder-core/beholder/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestMDNSHost(t *testing.T) {
	cases := map[string]string{
		"srv_ab12cd34": "beholder-ab12cd34.local",
		"srv_ABCDEF12": "beholder-abcdef12.local",
		"":             "beholder-server.local",
		"srv_a_b":      "beholder-a-b.local",
	}
	for input, want := range cases {
		if got := MDNSHost(input); got != want {
			t.Errorf("MDNSHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsPublicIP(t *testing.T) {
	cases := map[string]bool{
		"203.0.113.42": true,
		"8.8.8.8":      true,
		"10.0.0.1":     false,
		"172.18.0.1":   false,
		"192.168.1.1":  false,
		"127.0.0.1":    false,
		"fe80::1":      false,
		"not-an-ip":    false,
	}
	for value, want := range cases {
		if got := IsPublicIP(value); got != want {
			t.Errorf("IsPublicIP(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestIsCGNAT(t *testing.T) {
	cases := map[string]bool{
		"100.64.0.1":    true,
		"100.127.255.1": true,
		"100.63.255.1":  false,
		"8.8.8.8":       false,
		"10.0.0.1":      false,
	}
	for value, want := range cases {
		if got := IsCGNAT(value); got != want {
			t.Errorf("IsCGNAT(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestDetectPublicIPFallback(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "not-an-ip")
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "203.0.113.9")
	}))
	defer good.Close()

	ip, err := DetectPublicIPFromConfig(context.Background(), config.PublicIPConfig{
		Enabled:      true,
		URL:          bad.URL,
		FallbackURLs: []string{good.URL},
	})
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if ip != "203.0.113.9" {
		t.Fatalf("ip = %q", ip)
	}
}

func TestUpdateDDNSPostWithHeaders(t *testing.T) {
	var method, header, formIP string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		header = r.Header.Get("X-Token")
		_ = r.ParseForm()
		formIP = r.PostForm.Get("ip")
		fmt.Fprint(w, "OK")
	}))
	defer server.Close()

	err := UpdateDDNS(context.Background(), config.DDNSConfig{
		Enabled:   true,
		UpdateURL: server.URL + "/update",
		Method:    "POST",
		Headers:   map[string]string{"X-Token": "secret"},
	}, "198.51.100.7")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if method != http.MethodPost {
		t.Fatalf("method = %s", method)
	}
	if header != "secret" {
		t.Fatalf("header = %q", header)
	}
	if formIP != "198.51.100.7" {
		t.Fatalf("form ip = %q", formIP)
	}
}

func TestFetchPublicIPAndUpdateDDNS(t *testing.T) {
	var receivedIP string

	publicIPServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "203.0.113.42\n")
	}))
	defer publicIPServer.Close()

	ddnsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedIP = r.URL.Query().Get("ip")
		fmt.Fprint(w, "OK")
	}))
	defer ddnsServer.Close()

	m := New(Options{
		Logger: testLogger(),
		Config: config.NetworkConfig{
			PublicIP: config.PublicIPConfig{Enabled: true, URL: publicIPServer.URL},
			DDNS:     config.DDNSConfig{Enabled: true, UpdateURL: ddnsServer.URL + "/update?ip={ip}&token=secret"},
		},
	})

	ctx := context.Background()
	ip, err := m.fetchPublicIP(ctx)
	if err != nil {
		t.Fatalf("fetchPublicIP: %v", err)
	}
	if ip != "203.0.113.42" {
		t.Fatalf("ip = %q, want 203.0.113.42", ip)
	}

	if err := m.updateDDNS(ctx, ip); err != nil {
		t.Fatalf("updateDDNS: %v", err)
	}
	if receivedIP != "203.0.113.42" {
		t.Fatalf("DDNS received ip = %q", receivedIP)
	}
}

func TestUpdateDDNSAppendsIPWhenNoPlaceholder(t *testing.T) {
	var receivedIP string

	ddnsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedIP = r.URL.Query().Get("ip")
		fmt.Fprint(w, "OK")
	}))
	defer ddnsServer.Close()

	m := New(Options{
		Logger: testLogger(),
		Config: config.NetworkConfig{
			DDNS: config.DDNSConfig{Enabled: true, UpdateURL: ddnsServer.URL + "/update?token=secret"},
		},
	})

	if err := m.updateDDNS(context.Background(), "198.51.100.7"); err != nil {
		t.Fatalf("updateDDNS: %v", err)
	}
	if receivedIP != "198.51.100.7" {
		t.Fatalf("DDNS received ip = %q", receivedIP)
	}
}

func TestFetchPublicIPRejectsInvalidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>not an ip</html>")
	}))
	defer server.Close()

	m := New(Options{
		Logger: testLogger(),
		Config: config.NetworkConfig{
			PublicIP: config.PublicIPConfig{Enabled: true, URL: server.URL},
		},
	})

	if _, err := m.fetchPublicIP(context.Background()); err == nil {
		t.Fatal("fetchPublicIP accepted an invalid IP")
	}
}
