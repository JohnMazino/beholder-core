// SPDX-License-Identifier: MIT

package metrics

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func collectSensors() ([]FanInfo, []PowerInfo, error) {
	fans, fansErr := collectFans()
	power, powerErr := collectPower()
	if fansErr != nil {
		return fans, power, fansErr
	}
	if powerErr != nil {
		return fans, power, powerErr
	}
	return fans, power, nil
}

func collectFans() ([]FanInfo, error) {
	paths, err := filepath.Glob("/sys/class/hwmon/hwmon*/fan*_input")
	if err != nil {
		return nil, err
	}

	fans := make([]FanInfo, 0, len(paths))
	for _, path := range paths {
		value, err := readFloat(path)
		if err != nil || value <= 0 {
			continue
		}
		dir := filepath.Dir(path)
		base := filepath.Base(path)
		index := strings.TrimSuffix(strings.TrimPrefix(base, "fan"), "_input")
		name := "fan" + index
		if raw, err := os.ReadFile(filepath.Join(dir, "fan"+index+"_label")); err == nil {
			if label := strings.TrimSpace(string(raw)); label != "" {
				name = label
			}
		} else if raw, err := os.ReadFile(filepath.Join(dir, "name")); err == nil {
			if chip := strings.TrimSpace(string(raw)); chip != "" {
				name = chip + " " + name
			}
		}
		fans = append(fans, FanInfo{Name: name, RPM: value})
	}
	sort.Slice(fans, func(i, j int) bool { return fans[i].Name < fans[j].Name })
	return fans, nil
}

func collectPower() ([]PowerInfo, error) {
	paths, err := filepath.Glob("/sys/class/power_supply/*")
	if err != nil {
		return nil, err
	}

	power := make([]PowerInfo, 0, len(paths))
	for _, dir := range paths {
		name := filepath.Base(dir)
		info := PowerInfo{Name: name}
		info.Type = readString(filepath.Join(dir, "type"))
		info.Status = readString(filepath.Join(dir, "status"))

		if online, err := readFloat(filepath.Join(dir, "online")); err == nil {
			value := online > 0
			info.Online = &value
		}
		if capacity, err := readFloat(filepath.Join(dir, "capacity")); err == nil {
			info.Capacity = capacity
		}
		if energy, err := readMicro(filepath.Join(dir, "energy_now")); err == nil {
			info.EnergyNow = energy / 1e6 // uWh -> Wh
		}
		if powerNow, err := readMicro(filepath.Join(dir, "power_now")); err == nil {
			info.PowerNow = powerNow / 1e6 // uW -> W
		}
		if voltage, err := readMicro(filepath.Join(dir, "voltage_now")); err == nil {
			info.VoltageNow = voltage / 1e6 // uV -> V
		}

		if info.Type == "" && info.Status == "" && info.Online == nil && info.Capacity == 0 &&
			info.EnergyNow == 0 && info.PowerNow == 0 && info.VoltageNow == 0 {
			continue
		}
		power = append(power, info)
	}
	sort.Slice(power, func(i, j int) bool { return power[i].Name < power[j].Name })
	return power, nil
}

func readString(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func readMicro(path string) (float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
}
