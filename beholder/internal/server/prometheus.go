// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

	"beholder-core/beholder/internal/metrics"
)

func (s *Server) handlePrometheus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	snapshot := s.Current()
	var b bytes.Buffer
	serverID := s.serverInfo.ID
	host := ""
	if snapshot != nil {
		serverID = snapshot.Server.ID
		host = snapshot.Host.Hostname
	}

	up := 0
	if snapshot != nil {
		up = 1
	}
	fmt.Fprintf(&b, "# HELP beholder_up Agent is producing snapshots.\n# TYPE beholder_up gauge\n")
	fmt.Fprintf(&b, "beholder_up{server=%q,host=%q} %d\n", serverID, host, up)
	if snapshot == nil {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write(b.Bytes())
		return
	}

	fmt.Fprintf(&b, "# HELP beholder_snapshot_age_seconds Age of the latest snapshot.\n# TYPE beholder_snapshot_age_seconds gauge\n")
	fmt.Fprintf(&b, "beholder_snapshot_age_seconds{server=%q} %.0f\n", serverID, time.Since(snapshot.Timestamp).Seconds())

	fmt.Fprintf(&b, "# HELP beholder_cpu_usage_percent CPU usage.\n# TYPE beholder_cpu_usage_percent gauge\n")
	fmt.Fprintf(&b, "beholder_cpu_usage_percent{server=%q} %.4f\n", serverID, snapshot.CPU.UsagePercent)
	if snapshot.CPU.TempC != nil {
		fmt.Fprintf(&b, "# HELP beholder_cpu_temperature_celsius CPU temperature.\n# TYPE beholder_cpu_temperature_celsius gauge\n")
		fmt.Fprintf(&b, "beholder_cpu_temperature_celsius{server=%q} %.2f\n", serverID, *snapshot.CPU.TempC)
	}

	fmt.Fprintf(&b, "# HELP beholder_memory_used_bytes Used memory.\n# TYPE beholder_memory_used_bytes gauge\n")
	fmt.Fprintf(&b, "beholder_memory_used_bytes{server=%q} %d\n", serverID, snapshot.Memory.Used)
	fmt.Fprintf(&b, "# HELP beholder_memory_total_bytes Total memory.\n# TYPE beholder_memory_total_bytes gauge\n")
	fmt.Fprintf(&b, "beholder_memory_total_bytes{server=%q} %d\n", serverID, snapshot.Memory.Total)
	fmt.Fprintf(&b, "# HELP beholder_memory_used_percent Used memory percent.\n# TYPE beholder_memory_used_percent gauge\n")
	fmt.Fprintf(&b, "beholder_memory_used_percent{server=%q} %.4f\n", serverID, snapshot.Memory.UsedPercent)

	fmt.Fprintf(&b, "# HELP beholder_disk_used_bytes Used bytes per mount.\n# TYPE beholder_disk_used_bytes gauge\n")
	fmt.Fprintf(&b, "# HELP beholder_disk_total_bytes Total bytes per mount.\n# TYPE beholder_disk_total_bytes gauge\n")
	fmt.Fprintf(&b, "# HELP beholder_disk_used_percent Used percent per mount.\n# TYPE beholder_disk_used_percent gauge\n")
	for _, disk := range snapshot.Disks {
		fmt.Fprintf(&b, "beholder_disk_used_bytes{server=%q,mount=%q,device=%q} %d\n", serverID, disk.Mount, disk.Device, disk.Used)
		fmt.Fprintf(&b, "beholder_disk_total_bytes{server=%q,mount=%q,device=%q} %d\n", serverID, disk.Mount, disk.Device, disk.Total)
		fmt.Fprintf(&b, "beholder_disk_used_percent{server=%q,mount=%q,device=%q} %.4f\n", serverID, disk.Mount, disk.Device, disk.UsedPercent)
	}

	fmt.Fprintf(&b, "# HELP beholder_network_rx_bytes_per_second Receive rate per interface.\n# TYPE beholder_network_rx_bytes_per_second gauge\n")
	fmt.Fprintf(&b, "# HELP beholder_network_tx_bytes_per_second Transmit rate per interface.\n# TYPE beholder_network_tx_bytes_per_second gauge\n")
	for _, network := range snapshot.Network {
		fmt.Fprintf(&b, "beholder_network_rx_bytes_per_second{server=%q,iface=%q} %d\n", serverID, network.Iface, network.RxBytesPerSec)
		fmt.Fprintf(&b, "beholder_network_tx_bytes_per_second{server=%q,iface=%q} %d\n", serverID, network.Iface, network.TxBytesPerSec)
	}

	fmt.Fprintf(&b, "# HELP beholder_gpu_busy_percent GPU utilization.\n# TYPE beholder_gpu_busy_percent gauge\n")
	fmt.Fprintf(&b, "# HELP beholder_gpu_temperature_celsius GPU temperature.\n# TYPE beholder_gpu_temperature_celsius gauge\n")
	for _, gpu := range snapshot.GPUs {
		labels := fmt.Sprintf("server=%q,vendor=%q,name=%q,index=%q", serverID, gpu.Vendor, gpu.Name, fmt.Sprint(gpu.Index))
		if gpu.BusyPercent != nil {
			fmt.Fprintf(&b, "beholder_gpu_busy_percent{%s} %.4f\n", labels, *gpu.BusyPercent)
		}
		if gpu.TempC != nil {
			fmt.Fprintf(&b, "beholder_gpu_temperature_celsius{%s} %.2f\n", labels, *gpu.TempC)
		}
	}

	fmt.Fprintf(&b, "# HELP beholder_docker_containers_total Docker containers by state.\n# TYPE beholder_docker_containers_total gauge\n")
	states := map[string]int{}
	for _, container := range snapshot.Docker.Containers {
		states[container.State]++
	}
	for state, count := range states {
		fmt.Fprintf(&b, "beholder_docker_containers_total{server=%q,state=%q} %d\n", serverID, state, count)
	}
	fmt.Fprintf(&b, "# HELP beholder_docker_container_cpu_percent Container CPU percent.\n# TYPE beholder_docker_container_cpu_percent gauge\n")
	fmt.Fprintf(&b, "# HELP beholder_docker_container_memory_bytes Container memory usage.\n# TYPE beholder_docker_container_memory_bytes gauge\n")
	for _, container := range snapshot.Docker.Containers {
		if container.State != "running" {
			continue
		}
		fmt.Fprintf(&b, "beholder_docker_container_cpu_percent{server=%q,name=%q} %.4f\n", serverID, container.Name, container.CPUPercent)
		fmt.Fprintf(&b, "beholder_docker_container_memory_bytes{server=%q,name=%q} %d\n", serverID, container.Name, container.MemUsed)
	}

	fmt.Fprintf(&b, "# HELP beholder_collector_ok Collector status (1 ok, 0 error).\n# TYPE beholder_collector_ok gauge\n")
	for name, value := range collectorStatusMap(snapshot.CollectorStatus) {
		ok := 1
		if value != metrics.CollectorOK && value != metrics.CollectorDisabled {
			ok = 0
		}
		fmt.Fprintf(&b, "beholder_collector_ok{server=%q,collector=%q} %d\n", serverID, name, ok)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(b.Bytes())
}

func collectorStatusMap(status metrics.CollectorStatus) map[string]string {
	return map[string]string{
		"host": status.Host, "cpu": status.CPU, "memory": status.Memory,
		"disk": status.Disk, "disk_io": status.DiskIO, "network": status.Network,
		"gpu": status.GPU, "docker": status.Docker, "processes": status.Processes,
		"services": status.Services, "sensors": status.Sensors,
		"raid": status.RAID, "zfs": status.ZFS, "smart": status.SMART,
	}
}
