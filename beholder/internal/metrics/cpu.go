// SPDX-License-Identifier: MIT

package metrics

import (
	"strings"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/host"
	"github.com/shirou/gopsutil/load"
)

func collectHost() (HostInfo, error) {
	h := HostInfo{}
	info, err := host.Info()
	if err != nil {
		return h, err
	}
	h.Hostname = info.Hostname
	h.OS = strings.TrimSpace(info.Platform + " " + strings.Trim(info.PlatformVersion, `"`))
	h.Kernel = info.KernelVersion
	h.Arch = info.KernelArch
	h.UptimeSec = info.Uptime
	return h, nil
}

func (c *Collector) collectCPU() (CPUInfo, error) {
	info := CPUInfo{}
	var collectErr error

	if c.cpuModel == "" {
		if infos, err := cpu.Info(); err == nil && len(infos) > 0 {
			c.cpuModel = infos[0].ModelName
		}
	}
	info.Model = c.cpuModel

	// Percent(0, true) reports usage since the previous call. The first ever
	// call would be empty or zero, so take one short blocking sample instead.
	perCore, err := cpu.Percent(0, true)
	if err != nil {
		perCore = nil
		collectErr = err
	}
	if !c.cpuPrimed {
		if warm, err := cpu.Percent(200*time.Millisecond, true); err == nil {
			perCore = warm
			collectErr = nil
		}
		c.cpuPrimed = true
	}

	info.PerCore = perCore
	if len(perCore) > 0 {
		var sum float64
		for _, v := range perCore {
			sum += v
		}
		info.UsagePercent = sum / float64(len(perCore))
	}

	if avg, err := load.Avg(); err == nil {
		info.Load = []float64{avg.Load1, avg.Load5, avg.Load15}
	}

	info.TempC = cpuTemperature()
	return info, collectErr
}

// cpuTemperature picks the hottest CPU-related sensor. GPU and board sensors
// are ignored so the number means what the field says it means.
func cpuTemperature() *float64 {
	sensors, err := host.SensorsTemperatures()
	if err != nil || len(sensors) == 0 {
		return nil
	}

	keywords := []string{"coretemp", "k10temp", "zenpower", "cpu", "package", "tctl", "tdie"}
	var best float64
	found := false
	for _, s := range sensors {
		key := strings.ToLower(s.SensorKey)
		matched := false
		for _, k := range keywords {
			if strings.Contains(key, k) {
				matched = true
				break
			}
		}
		if !matched || s.Temperature <= 0 {
			continue
		}
		if !found || s.Temperature > best {
			best = s.Temperature
			found = true
		}
	}
	if !found {
		return nil
	}
	return &best
}
