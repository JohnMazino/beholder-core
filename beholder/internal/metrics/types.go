// SPDX-License-Identifier: MIT

package metrics

import "time"

// SchemaVersion is bumped whenever the JSON contract changes incompatibly.
const SchemaVersion = 2

// Snapshot is the single JSON document the mobile app consumes and that the
// local CLI prints. Keep this stable: the app depends on it.
type Snapshot struct {
	Schema          int             `json:"schema"`
	Timestamp       time.Time       `json:"timestamp"`
	Server          ServerInfo      `json:"server"`
	Host            HostInfo        `json:"host"`
	CPU             CPUInfo         `json:"cpu"`
	Memory          MemoryInfo      `json:"memory"`
	Disks           []DiskInfo      `json:"disks"`
	DiskIO          []DiskIOInfo    `json:"disk_io,omitempty"`
	Network         []NetworkInfo   `json:"network"`
	GPUs            []GPUInfo       `json:"gpus"`
	Docker          DockerInfo      `json:"docker"`
	Processes       []ProcessInfo   `json:"processes,omitempty"`
	Services        []ServiceInfo   `json:"services,omitempty"`
	Fans            []FanInfo       `json:"fans,omitempty"`
	Power           []PowerInfo     `json:"power,omitempty"`
	RAID            []RAIDInfo      `json:"raid,omitempty"`
	ZFS             []ZFSInfo       `json:"zfs,omitempty"`
	SMART           []SMARTInfo     `json:"smart,omitempty"`
	CollectorStatus CollectorStatus `json:"collector_status"`
	Status          string          `json:"status"`
	Alerts          []Alert         `json:"alerts"`
}

type CollectorStatus struct {
	Host      string `json:"host"`
	CPU       string `json:"cpu"`
	Memory    string `json:"memory"`
	Disk      string `json:"disk"`
	DiskIO    string `json:"disk_io"`
	Network   string `json:"network"`
	GPU       string `json:"gpu"`
	Docker    string `json:"docker"`
	Processes string `json:"processes"`
	Services  string `json:"services"`
	Sensors   string `json:"sensors"`
	RAID      string `json:"raid"`
	ZFS       string `json:"zfs"`
	SMART     string `json:"smart"`
}

type ServerInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type HostInfo struct {
	Hostname  string `json:"hostname"`
	OS        string `json:"os"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	UptimeSec uint64 `json:"uptime_sec"`
}

type CPUInfo struct {
	Model        string    `json:"model"`
	UsagePercent float64   `json:"usage_percent"`
	PerCore      []float64 `json:"per_core"`
	Load         []float64 `json:"load"`
	TempC        *float64  `json:"temp_c,omitempty"`
}

type MemoryInfo struct {
	Total       uint64  `json:"total"`
	Used        uint64  `json:"used"`
	Available   uint64  `json:"available"`
	UsedPercent float64 `json:"used_percent"`
	SwapTotal   uint64  `json:"swap_total"`
	SwapUsed    uint64  `json:"swap_used"`
	SwapPercent float64 `json:"swap_percent"`
}

type DiskInfo struct {
	Device            string  `json:"device"`
	Mount             string  `json:"mount"`
	FSType            string  `json:"fstype"`
	Total             uint64  `json:"total"`
	Used              uint64  `json:"used"`
	Free              uint64  `json:"free"`
	UsedPercent       float64 `json:"used_percent"`
	InodesTotal       uint64  `json:"inodes_total"`
	InodesUsed        uint64  `json:"inodes_used"`
	InodesUsedPercent float64 `json:"inodes_used_percent"`
}

type DiskIOInfo struct {
	Device      string `json:"device"`
	ReadBytes   uint64 `json:"read_bytes"`
	WriteBytes  uint64 `json:"write_bytes"`
	ReadOps     uint64 `json:"read_ops"`
	WriteOps    uint64 `json:"write_ops"`
	ReadTimeMs  uint64 `json:"read_time_ms"`
	WriteTimeMs uint64 `json:"write_time_ms"`
}

type NetworkInfo struct {
	Iface         string `json:"iface"`
	Up            bool   `json:"up"`
	MTU           int    `json:"mtu"`
	MAC           string `json:"mac,omitempty"`
	RxBytesPerSec uint64 `json:"rx_bytes_per_sec"`
	TxBytesPerSec uint64 `json:"tx_bytes_per_sec"`
	RxTotalBytes  uint64 `json:"rx_total_bytes"`
	TxTotalBytes  uint64 `json:"tx_total_bytes"`
	Errin         uint64 `json:"errin"`
	Errout        uint64 `json:"errout"`
	Dropin        uint64 `json:"dropin"`
	Dropout       uint64 `json:"dropout"`
}

type GPUInfo struct {
	Index       int      `json:"index"`
	Vendor      string   `json:"vendor"`
	Name        string   `json:"name"`
	BusyPercent *float64 `json:"busy_percent,omitempty"`
	TempC       *float64 `json:"temp_c,omitempty"`
	MemUsed     uint64   `json:"mem_used_bytes"`
	MemTotal    uint64   `json:"mem_total_bytes"`
}

type DockerInfo struct {
	Available  bool            `json:"available"`
	Error      string          `json:"error,omitempty"`
	Containers []ContainerInfo `json:"containers"`
}

type ContainerInfo struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Image        string  `json:"image"`
	State        string  `json:"state"`
	Status       string  `json:"status"`
	Health       string  `json:"health,omitempty"`
	RestartCount int     `json:"restart_count"`
	StartedAt    string  `json:"started_at,omitempty"`
	UptimeSec    uint64  `json:"uptime_sec"`
	CPUPercent   float64 `json:"cpu_percent"`
	MemUsed      uint64  `json:"mem_used_bytes"`
	MemLimit     uint64  `json:"mem_limit_bytes"`
	MemPercent   float64 `json:"mem_percent"`
	NetRxBytes   uint64  `json:"net_rx_bytes"`
	NetTxBytes   uint64  `json:"net_tx_bytes"`
	PIDs         uint64  `json:"pids"`
	BlockRead    uint64  `json:"block_read_bytes"`
	BlockWrite   uint64  `json:"block_write_bytes"`
}

type ProcessInfo struct {
	PID         int32   `json:"pid"`
	Name        string  `json:"name"`
	CPUPercent  float64 `json:"cpu_percent"`
	MemoryPerc  float32 `json:"memory_percent"`
	RSSBytes    uint64  `json:"rss_bytes"`
	CommandLine string  `json:"command_line,omitempty"`
}

type ServiceInfo struct {
	Name        string `json:"name"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description,omitempty"`
}

type FanInfo struct {
	Name string  `json:"name"`
	RPM  float64 `json:"rpm"`
}

type PowerInfo struct {
	Name       string  `json:"name"`
	Type       string  `json:"type"`
	Status     string  `json:"status,omitempty"`
	Online     *bool   `json:"online,omitempty"`
	Capacity   float64 `json:"capacity_percent,omitempty"`
	EnergyNow  float64 `json:"energy_now_wh,omitempty"`
	PowerNow   float64 `json:"power_now_w,omitempty"`
	VoltageNow float64 `json:"voltage_now_v,omitempty"`
}

type RAIDInfo struct {
	Name    string `json:"name"`
	Level   string `json:"level"`
	State   string `json:"state"`
	Devices int    `json:"devices"`
	Failed  int    `json:"failed"`
}

type ZFSInfo struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Size  uint64 `json:"size_bytes"`
	Alloc uint64 `json:"alloc_bytes"`
	Free  uint64 `json:"free_bytes"`
}

type SMARTInfo struct {
	Device string   `json:"device"`
	Model  string   `json:"model,omitempty"`
	Passed bool     `json:"passed"`
	TempC  *float64 `json:"temp_c,omitempty"`
}

type Alert struct {
	Level   string `json:"level"`
	Metric  string `json:"metric"`
	Message string `json:"message"`
}

const (
	StatusOK       = "ok"
	StatusWarn     = "warn"
	StatusCritical = "critical"
)

const (
	CollectorOK          = "ok"
	CollectorDisabled    = "disabled"
	CollectorUnavailable = "unavailable"
)
