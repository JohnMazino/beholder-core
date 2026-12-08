// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

func TestDockerCollector(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[
			{"Id":"0123456789abcdef","Names":["/web"],"Image":"nginx:latest","State":"running","Status":"Up 2 hours"}
		]`)
	})
	mux.HandleFunc("/containers/0123456789abcdef/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"cpu_stats": {
				"cpu_usage": {"total_usage": 2000000, "percpu_usage": [1000000, 1000000]},
				"system_cpu_usage": 20000000,
				"online_cpus": 2
			},
			"precpu_stats": {
				"cpu_usage": {"total_usage": 1000000},
				"system_cpu_usage": 10000000
			},
			"memory_stats": {
				"usage": 104857600,
				"limit": 1073741824,
				"stats": {"cache": 10485760}
			},
			"networks": {
				"eth0": {"rx_bytes": 1000, "tx_bytes": 2000}
			}
		}`)
	})

	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})

	collector := newDockerCollector(socketPath)
	info := collector.collect(context.Background())

	if !info.Available {
		t.Fatalf("docker unavailable: %s", info.Error)
	}
	if len(info.Containers) != 1 {
		t.Fatalf("containers = %d, want 1", len(info.Containers))
	}

	c := info.Containers[0]
	if c.Name != "web" || c.State != "running" {
		t.Fatalf("container = %+v", c)
	}
	if c.CPUPercent < 19.9 || c.CPUPercent > 20.1 {
		t.Fatalf("cpu = %v, want ~20", c.CPUPercent)
	}
	if c.MemUsed != 94371840 {
		t.Fatalf("mem used = %d, want 94371840", c.MemUsed)
	}
	if c.MemLimit != 1073741824 {
		t.Fatalf("mem limit = %d", c.MemLimit)
	}
	if c.NetRxBytes != 1000 || c.NetTxBytes != 2000 {
		t.Fatalf("net = %d/%d", c.NetRxBytes, c.NetTxBytes)
	}
}
