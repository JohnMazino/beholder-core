// SPDX-License-Identifier: MIT

package metrics

import "github.com/shirou/gopsutil/mem"

func collectMemory() (MemoryInfo, error) {
	info := MemoryInfo{}

	v, err := mem.VirtualMemory()
	if err == nil {
		info.Total = v.Total
		info.Used = v.Used
		info.Available = v.Available
		info.UsedPercent = v.UsedPercent
	}
	if sw, swapErr := mem.SwapMemory(); swapErr == nil {
		info.SwapTotal = sw.Total
		info.SwapUsed = sw.Used
		info.SwapPercent = sw.UsedPercent
	}
	return info, err
}
