// SPDX-License-Identifier: MIT

package metrics

import (
	"sort"
	"strings"

	"github.com/shirou/gopsutil/disk"
)

func collectDiskIO() ([]DiskIOInfo, error) {
	counters, err := disk.IOCounters()
	if err != nil {
		return nil, err
	}

	out := make([]DiskIOInfo, 0, len(counters))
	for name, c := range counters {
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		out = append(out, DiskIOInfo{
			Device:      name,
			ReadBytes:   c.ReadBytes,
			WriteBytes:  c.WriteBytes,
			ReadOps:     c.ReadCount,
			WriteOps:    c.WriteCount,
			ReadTimeMs:  c.ReadTime,
			WriteTimeMs: c.WriteTime,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out, nil
}
