// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// collectGPUs discovers GPUs from sysfs and enriches NVIDIA cards with
// nvidia-smi when it is available. AMD cards are read directly from sysfs.
func collectGPUs(ctx context.Context) ([]GPUInfo, error) {
	nvidia := nvidiaGPUs(ctx)
	out := make([]GPUInfo, 0, 2)
	seen := make(map[string]bool)
	nvidiaUsed := 0

	devices, err := filepath.Glob("/sys/class/drm/card[0-9]*/device")
	if err != nil {
		return nil, err
	}
	for _, dev := range devices {
		real, err := filepath.EvalSymlinks(dev)
		if err != nil {
			real = dev
		}
		if seen[real] {
			continue
		}
		vendorBytes, err := os.ReadFile(filepath.Join(dev, "vendor"))
		if err != nil {
			continue
		}
		seen[real] = true

		switch strings.TrimSpace(string(vendorBytes)) {
		case "0x1002":
			out = append(out, amdGPU(dev, len(out)))
		case "0x10de":
			var gpu GPUInfo
			if nvidiaUsed < len(nvidia) {
				gpu = nvidia[nvidiaUsed]
				nvidiaUsed++
			} else {
				gpu = GPUInfo{Vendor: "nvidia", Name: "NVIDIA GPU"}
			}
			gpu.Index = len(out)
			out = append(out, gpu)
		case "0x8086":
			out = append(out, GPUInfo{Vendor: "intel", Name: "Intel GPU", Index: len(out)})
		}
	}

	// nvidia-smi can report GPUs sysfs does not expose (e.g. in containers).
	for nvidiaUsed < len(nvidia) {
		gpu := nvidia[nvidiaUsed]
		gpu.Index = len(out)
		out = append(out, gpu)
		nvidiaUsed++
	}
	return out, nil
}

func amdGPU(dev string, index int) GPUInfo {
	gpu := GPUInfo{Index: index, Vendor: "amd", Name: "AMD GPU"}

	if v, err := readFloat(filepath.Join(dev, "gpu_busy_percent")); err == nil {
		gpu.BusyPercent = &v
	}
	if v, err := readUint(filepath.Join(dev, "mem_info_vram_total")); err == nil {
		gpu.MemTotal = v
	}
	if v, err := readUint(filepath.Join(dev, "mem_info_vram_used")); err == nil {
		gpu.MemUsed = v
	}
	if temp, err := hwmonTemp(dev); err == nil {
		gpu.TempC = &temp
	}
	return gpu
}

func hwmonTemp(dev string) (float64, error) {
	paths, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*", "temp1_input"))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		milli, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
		if err != nil || milli <= 0 {
			continue
		}
		return float64(milli) / 1000, nil
	}
	return 0, errors.New("no temperature sensor")
}

func nvidiaGPUs(ctx context.Context) []GPUInfo {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=index,name,utilization.gpu,temperature.gpu,memory.used,memory.total",
		"--format=csv,noheader,nounits")
	output, err := cmd.Output()
	if err != nil {
		return nil
	}

	var gpus []GPUInfo
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Split(line, ",")
		if len(fields) < 6 {
			continue
		}
		index, _ := strconv.Atoi(strings.TrimSpace(fields[0]))
		gpu := GPUInfo{Index: index, Vendor: "nvidia", Name: strings.TrimSpace(fields[1])}

		if v, err := strconv.ParseFloat(strings.TrimSpace(fields[2]), 64); err == nil {
			gpu.BusyPercent = &v
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(fields[3]), 64); err == nil {
			gpu.TempC = &v
		}
		if v, err := strconv.ParseUint(strings.TrimSpace(fields[4]), 10, 64); err == nil {
			gpu.MemUsed = v * 1024 * 1024
		}
		if v, err := strconv.ParseUint(strings.TrimSpace(fields[5]), 10, 64); err == nil {
			gpu.MemTotal = v * 1024 * 1024
		}
		gpus = append(gpus, gpu)
	}
	return gpus
}

func readFloat(path string) (float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
}

func readUint(path string) (uint64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
}
