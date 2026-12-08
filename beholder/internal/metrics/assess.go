// SPDX-License-Identifier: MIT

package metrics

import (
	"fmt"

	"beholder-core/beholder/internal/config"
)

func assess(s *Snapshot, thresholds config.ThresholdsConfig) {
	var alerts []Alert

	add := func(level, metric, message string) {
		alerts = append(alerts, Alert{Level: level, Metric: metric, Message: message})
	}
	ok := func(status string) bool { return status == CollectorOK }

	if thresholds.CPUPercent > 0 && ok(s.CollectorStatus.CPU) {
		switch {
		case s.CPU.UsagePercent >= thresholds.CPUPercent:
			add(StatusCritical, "cpu", fmt.Sprintf("CPU usage %.1f%% >= %.0f%%", s.CPU.UsagePercent, thresholds.CPUPercent))
		case s.CPU.UsagePercent >= thresholds.CPUPercent*0.8:
			add(StatusWarn, "cpu", fmt.Sprintf("CPU usage %.1f%% is close to %.0f%%", s.CPU.UsagePercent, thresholds.CPUPercent))
		}
	}

	if s.CPU.TempC != nil && thresholds.TempC > 0 && ok(s.CollectorStatus.CPU) {
		switch {
		case *s.CPU.TempC >= thresholds.TempC:
			add(StatusCritical, "cpu.temp", fmt.Sprintf("CPU temperature %.1f°C >= %.0f°C", *s.CPU.TempC, thresholds.TempC))
		case *s.CPU.TempC >= thresholds.TempC*0.85:
			add(StatusWarn, "cpu.temp", fmt.Sprintf("CPU temperature %.1f°C is high", *s.CPU.TempC))
		}
	}

	if thresholds.MemPercent > 0 && ok(s.CollectorStatus.Memory) {
		switch {
		case s.Memory.UsedPercent >= thresholds.MemPercent:
			add(StatusCritical, "memory", fmt.Sprintf("memory usage %.1f%% >= %.0f%%", s.Memory.UsedPercent, thresholds.MemPercent))
		case s.Memory.UsedPercent >= thresholds.MemPercent*0.85:
			add(StatusWarn, "memory", fmt.Sprintf("memory usage %.1f%% is high", s.Memory.UsedPercent))
		}
	}

	if thresholds.DiskPercent > 0 && ok(s.CollectorStatus.Disk) {
		for _, disk := range s.Disks {
			switch {
			case disk.UsedPercent >= thresholds.DiskPercent:
				add(StatusCritical, "disk:"+disk.Mount, fmt.Sprintf("%s usage %.1f%% >= %.0f%%", disk.Mount, disk.UsedPercent, thresholds.DiskPercent))
			case disk.UsedPercent >= thresholds.DiskPercent*0.85:
				add(StatusWarn, "disk:"+disk.Mount, fmt.Sprintf("%s usage %.1f%% is high", disk.Mount, disk.UsedPercent))
			}
		}
	}

	s.Alerts = alerts
	s.Status = StatusOK
	for _, a := range alerts {
		switch a.Level {
		case StatusCritical:
			s.Status = StatusCritical
		case StatusWarn:
			if s.Status != StatusCritical {
				s.Status = StatusWarn
			}
		}
	}
}
