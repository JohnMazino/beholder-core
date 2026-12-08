// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func collectRAID() ([]RAIDInfo, string) {
	data, err := os.ReadFile("/proc/mdstat")
	if os.IsNotExist(err) {
		return nil, CollectorDisabled
	}
	if err != nil {
		return nil, "error: " + err.Error()
	}

	var out []RAIDInfo
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, " : ") {
			continue
		}
		parts := strings.SplitN(line, " : ", 2)
		name := strings.TrimSpace(parts[0])
		fields := strings.Fields(parts[1])
		if name == "" || len(fields) < 2 {
			continue
		}
		info := RAIDInfo{Name: name, State: fields[0], Level: fields[1]}
		for _, device := range fields[2:] {
			info.Devices++
			if strings.Contains(device, "(F)") {
				info.Failed++
			}
		}
		out = append(out, info)
	}
	return out, CollectorOK
}

func collectZFS(ctx context.Context) ([]ZFSInfo, string) {
	if _, err := exec.LookPath("zpool"); err != nil {
		return nil, CollectorDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "zpool", "list", "-Hp", "-o", "name,size,alloc,free,health")
	output, err := cmd.Output()
	if err != nil {
		return nil, "error: " + err.Error()
	}

	var out []ZFSInfo
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		info := ZFSInfo{Name: fields[0], State: fields[4]}
		info.Size = parseUint(fields[1])
		info.Alloc = parseUint(fields[2])
		info.Free = parseUint(fields[3])
		out = append(out, info)
	}
	return out, CollectorOK
}

func collectSMART(ctx context.Context) ([]SMARTInfo, string) {
	if _, err := exec.LookPath("smartctl"); err != nil {
		return nil, CollectorDisabled
	}

	var out []SMARTInfo
	for _, device := range blockDevices() {
		cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cmd := exec.CommandContext(cmdCtx, "smartctl", "-H", "-j", "/dev/"+device)
		output, err := cmd.Output()
		cancel()
		if err != nil {
			continue
		}

		var parsed struct {
			ModelName   string `json:"model_name"`
			SmartStatus struct {
				Passed bool `json:"passed"`
			} `json:"smart_status"`
			Temperature struct {
				Current int `json:"current"`
			} `json:"temperature"`
		}
		if err := json.Unmarshal(output, &parsed); err != nil {
			continue
		}
		info := SMARTInfo{
			Device: "/dev/" + device,
			Model:  parsed.ModelName,
			Passed: parsed.SmartStatus.Passed,
		}
		if parsed.Temperature.Current != 0 {
			temp := float64(parsed.Temperature.Current)
			info.TempC = &temp
		}
		out = append(out, info)
	}
	return out, CollectorOK
}

func blockDevices() []string {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, "loop"),
			strings.HasPrefix(name, "ram"),
			strings.HasPrefix(name, "zram"),
			strings.HasPrefix(name, "dm-"),
			strings.HasPrefix(name, "md"),
			strings.HasPrefix(name, "sr"):
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/block", name, "device")); err != nil {
			continue
		}
		out = append(out, name)
	}
	return out
}

func parseUint(value string) uint64 {
	var result uint64
	for _, r := range value {
		if r < '0' || r > '9' {
			break
		}
		result = result*10 + uint64(r-'0')
	}
	return result
}
