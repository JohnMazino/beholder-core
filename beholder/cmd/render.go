// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"strings"
	"time"

	"beholder-core/beholder/internal/metrics"
)

func renderSnapshot(s metrics.Snapshot) string {
	var b strings.Builder

	fmt.Fprintf(&b, "BEHOLDER  %s (%s)  v%s\n", s.Server.Name, s.Server.ID, s.Server.Version)
	fmt.Fprintf(&b, "status: %s   time: %s\n", s.Status, s.Timestamp.Local().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "host: %s   %s   kernel %s   up %s\n\n",
		s.Host.Hostname, s.Host.OS, s.Host.Kernel, humanDuration(time.Duration(s.Host.UptimeSec)*time.Second))

	b.WriteString(renderCPU(s.CPU))
	b.WriteString("\n")
	b.WriteString(renderMemory(s.Memory))
	b.WriteString("\n")
	b.WriteString(renderDisks(s.Disks))
	b.WriteString("\n")
	b.WriteString(renderDiskIO(s.DiskIO))
	b.WriteString("\n")
	b.WriteString(renderNetwork(s.Network))
	b.WriteString("\n")
	b.WriteString(renderGPUs(s.GPUs))
	b.WriteString("\n")
	b.WriteString(renderDocker(s.Docker))
	b.WriteString("\n")
	b.WriteString(renderProcesses(s.Processes))
	b.WriteString("\n")
	b.WriteString(renderServices(s.Services))
	b.WriteString("\n")
	b.WriteString(renderSensors(s.Fans, s.Power))
	b.WriteString("\n")
	b.WriteString(renderStorage(s.RAID, s.ZFS, s.SMART))

	if issues := collectorIssues(s.CollectorStatus); len(issues) > 0 {
		b.WriteString("\nCOLLECTORS\n")
		for _, issue := range issues {
			fmt.Fprintf(&b, "  %s\n", issue)
		}
	}

	if len(s.Alerts) > 0 {
		b.WriteString("\nALERTS\n")
		for _, alert := range s.Alerts {
			fmt.Fprintf(&b, "  [%s] %s: %s\n", alert.Level, alert.Metric, alert.Message)
		}
	}
	return b.String()
}

func renderSection(s metrics.Snapshot, key string) string {
	switch key {
	case "cpu":
		return renderCPU(s.CPU)
	case "memory":
		return renderMemory(s.Memory)
	case "disk":
		return renderDisks(s.Disks)
	case "io":
		return renderDiskIO(s.DiskIO)
	case "network":
		return renderNetwork(s.Network)
	case "gpu":
		return renderGPUs(s.GPUs)
	case "docker":
		return renderDocker(s.Docker)
	case "processes":
		return renderProcesses(s.Processes)
	case "services":
		return renderServices(s.Services)
	case "sensors":
		return renderSensors(s.Fans, s.Power)
	case "storage":
		return renderStorage(s.RAID, s.ZFS, s.SMART)
	default:
		return renderSnapshot(s)
	}
}

func renderCPU(c metrics.CPUInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CPU: %s\n", c.Model)
	fmt.Fprintf(&b, "  usage: %.1f%%\n", c.UsagePercent)
	if len(c.PerCore) > 0 {
		parts := make([]string, len(c.PerCore))
		for i, v := range c.PerCore {
			parts[i] = fmt.Sprintf("%.0f%%", v)
		}
		fmt.Fprintf(&b, "  cores: %s\n", strings.Join(parts, " "))
	}
	if len(c.Load) == 3 {
		fmt.Fprintf(&b, "  load: %.2f %.2f %.2f\n", c.Load[0], c.Load[1], c.Load[2])
	}
	if c.TempC != nil {
		fmt.Fprintf(&b, "  temp: %.1f\xc2\xb0C\n", *c.TempC)
	}
	return b.String()
}

func renderMemory(m metrics.MemoryInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "MEMORY\n")
	fmt.Fprintf(&b, "  used %s / %s (%.1f%%)   available %s\n",
		humanBytes(m.Used), humanBytes(m.Total), m.UsedPercent, humanBytes(m.Available))
	if m.SwapTotal > 0 {
		fmt.Fprintf(&b, "  swap %s / %s (%.1f%%)\n",
			humanBytes(m.SwapUsed), humanBytes(m.SwapTotal), m.SwapPercent)
	}
	return b.String()
}

func renderDisks(disks []metrics.DiskInfo) string {
	var b strings.Builder
	b.WriteString("DISKS\n")
	if len(disks) == 0 {
		b.WriteString("  no physical filesystems found\n")
		return b.String()
	}
	for _, d := range disks {
		fmt.Fprintf(&b, "  %-16s %-8s %s / %s (%.1f%%)",
			d.Mount, d.FSType, humanBytes(d.Used), humanBytes(d.Total), d.UsedPercent)
		if d.InodesTotal > 0 {
			fmt.Fprintf(&b, "   inodes %.1f%%", d.InodesUsedPercent)
		}
		fmt.Fprintf(&b, "   %s\n", d.Device)
	}
	return b.String()
}

func renderDiskIO(io []metrics.DiskIOInfo) string {
	var b strings.Builder
	b.WriteString("DISK I/O\n")
	if len(io) == 0 {
		b.WriteString("  no disk I/O data\n")
		return b.String()
	}
	for _, d := range io {
		fmt.Fprintf(&b, "  %-12s read %-12s write %-12s ops r/w %d/%d\n",
			d.Device, humanBytes(d.ReadBytes), humanBytes(d.WriteBytes), d.ReadOps, d.WriteOps)
	}
	return b.String()
}

func renderNetwork(network []metrics.NetworkInfo) string {
	var b strings.Builder
	b.WriteString("NETWORK\n")
	if len(network) == 0 {
		b.WriteString("  no interfaces found\n")
		return b.String()
	}
	for _, n := range network {
		state := "up"
		if !n.Up {
			state = "down"
		}
		fmt.Fprintf(&b, "  %-12s %-4s rx %-12s tx %-12s   total rx %s, tx %s",
			n.Iface, state, humanRate(n.RxBytesPerSec), humanRate(n.TxBytesPerSec),
			humanBytes(n.RxTotalBytes), humanBytes(n.TxTotalBytes))
		if n.Errin+n.Errout+n.Dropin+n.Dropout > 0 {
			fmt.Fprintf(&b, "   errors in/out %d/%d drops %d/%d",
				n.Errin, n.Errout, n.Dropin, n.Dropout)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func renderGPUs(gpus []metrics.GPUInfo) string {
	var b strings.Builder
	b.WriteString("GPU\n")
	if len(gpus) == 0 {
		b.WriteString("  no GPUs detected\n")
		return b.String()
	}
	for _, g := range gpus {
		busy := "n/a"
		if g.BusyPercent != nil {
			busy = fmt.Sprintf("%.0f%%", *g.BusyPercent)
		}
		temp := "n/a"
		if g.TempC != nil {
			temp = fmt.Sprintf("%.0f\xc2\xb0C", *g.TempC)
		}
		mem := "n/a"
		if g.MemTotal > 0 {
			mem = fmt.Sprintf("%s / %s", humanBytes(g.MemUsed), humanBytes(g.MemTotal))
		}
		fmt.Fprintf(&b, "  [%d] %-6s %s   busy %s   temp %s   vram %s\n",
			g.Index, g.Vendor, g.Name, busy, temp, mem)
	}
	return b.String()
}

func renderDocker(d metrics.DockerInfo) string {
	var b strings.Builder
	if !d.Available {
		fmt.Fprintf(&b, "DOCKER  unavailable: %s\n", d.Error)
		return b.String()
	}
	running := 0
	for _, c := range d.Containers {
		if c.State == "running" {
			running++
		}
	}
	fmt.Fprintf(&b, "DOCKER  %d containers (%d running)\n", len(d.Containers), running)
	for _, c := range d.Containers {
		health := ""
		if c.Health != "" {
			health = " health=" + c.Health
		}
		if c.State == "running" {
			fmt.Fprintf(&b, "  %-24s %-9s cpu %5.1f%%   mem %s / %s (%.1f%%)   net rx %s tx %s   pids %d   restarts %d%s   up %s\n",
				c.Name, c.State, c.CPUPercent,
				humanBytes(c.MemUsed), humanBytes(c.MemLimit), c.MemPercent,
				humanBytes(c.NetRxBytes), humanBytes(c.NetTxBytes),
				c.PIDs, c.RestartCount, health,
				humanDuration(time.Duration(c.UptimeSec)*time.Second))
		} else {
			fmt.Fprintf(&b, "  %-24s %-9s %s   restarts %d%s\n", c.Name, c.State, c.Status, c.RestartCount, health)
		}
	}
	return b.String()
}

func renderProcesses(procs []metrics.ProcessInfo) string {
	var b strings.Builder
	b.WriteString("PROCESSES (top)\n")
	if len(procs) == 0 {
		b.WriteString("  no process data\n")
		return b.String()
	}
	for _, p := range procs {
		fmt.Fprintf(&b, "  %-7d %-20s cpu %5.1f%%   mem %4.1f%%   rss %s   %s\n",
			p.PID, p.Name, p.CPUPercent, p.MemoryPerc, humanBytes(p.RSSBytes), p.CommandLine)
	}
	return b.String()
}

func renderServices(services []metrics.ServiceInfo) string {
	var b strings.Builder
	b.WriteString("SERVICES (failed)\n")
	if len(services) == 0 {
		b.WriteString("  no failed services\n")
		return b.String()
	}
	for _, s := range services {
		fmt.Fprintf(&b, "  %-36s %-8s %-8s %s\n", s.Name, s.Active, s.Sub, s.Description)
	}
	return b.String()
}

func renderSensors(fans []metrics.FanInfo, power []metrics.PowerInfo) string {
	var b strings.Builder
	b.WriteString("SENSORS\n")
	if len(fans) == 0 && len(power) == 0 {
		b.WriteString("  no fans or power supplies exposed\n")
		return b.String()
	}
	for _, f := range fans {
		fmt.Fprintf(&b, "  fan %-20s %.0f RPM\n", f.Name, f.RPM)
	}
	for _, p := range power {
		fmt.Fprintf(&b, "  power %-18s type=%-8s status=%-12s", p.Name, p.Type, p.Status)
		if p.Online != nil {
			fmt.Fprintf(&b, " online=%v", *p.Online)
		}
		if p.Capacity > 0 {
			fmt.Fprintf(&b, " capacity=%.0f%%", p.Capacity)
		}
		if p.PowerNow > 0 {
			fmt.Fprintf(&b, " power=%.1fW", p.PowerNow)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func renderStorage(raid []metrics.RAIDInfo, zfs []metrics.ZFSInfo, smart []metrics.SMARTInfo) string {
	var b strings.Builder
	b.WriteString("STORAGE HEALTH\n")
	if len(raid) == 0 && len(zfs) == 0 && len(smart) == 0 {
		b.WriteString("  no RAID/ZFS/SMART data\n")
		return b.String()
	}
	for _, r := range raid {
		fmt.Fprintf(&b, "  raid %-10s %-8s %-8s devices %d failed %d\n", r.Name, r.Level, r.State, r.Devices, r.Failed)
	}
	for _, z := range zfs {
		fmt.Fprintf(&b, "  zfs  %-16s %-8s alloc %s / %s\n", z.Name, z.State, humanBytes(z.Alloc), humanBytes(z.Size))
	}
	for _, s := range smart {
		status := "PASSED"
		if !s.Passed {
			status = "FAILED"
		}
		temp := ""
		if s.TempC != nil {
			temp = fmt.Sprintf("  %.0f\xc2\xb0C", *s.TempC)
		}
		fmt.Fprintf(&b, "  smart %-14s %-8s %s%s\n", s.Device, status, s.Model, temp)
	}
	return b.String()
}

func collectorIssues(status metrics.CollectorStatus) []string {
	checks := []struct {
		name  string
		value string
	}{
		{"host", status.Host},
		{"cpu", status.CPU},
		{"memory", status.Memory},
		{"disk", status.Disk},
		{"disk_io", status.DiskIO},
		{"network", status.Network},
		{"gpu", status.GPU},
		{"docker", status.Docker},
		{"processes", status.Processes},
		{"services", status.Services},
		{"sensors", status.Sensors},
		{"raid", status.RAID},
		{"zfs", status.ZFS},
		{"smart", status.SMART},
	}
	var issues []string
	for _, check := range checks {
		if check.value == metrics.CollectorOK || check.value == metrics.CollectorDisabled {
			continue
		}
		issues = append(issues, check.name+": "+check.value)
	}
	return issues
}

func humanBytes(v uint64) string {
	const unit = 1024
	if v < unit {
		return fmt.Sprintf("%d B", v)
	}
	div, exp := uint64(unit), 0
	for n := v / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(v)/float64(div), "KMGTP"[exp])
}

func humanRate(v uint64) string {
	return humanBytes(v) + "/s"
}

func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	days := int64(d / (24 * time.Hour))
	d -= time.Duration(days) * 24 * time.Hour
	hours := int64(d / time.Hour)
	d -= time.Duration(hours) * time.Hour
	minutes := int64(d / time.Minute)
	d -= time.Duration(minutes) * time.Minute
	seconds := int64(d / time.Second)

	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh %dm", days, hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}
