// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"sort"
	"strings"

	"github.com/shirou/gopsutil/process"
)

func collectProcesses(ctx context.Context, top int) ([]ProcessInfo, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]ProcessInfo, 0, len(procs))
	for _, p := range procs {
		cpu, _ := p.CPUPercentWithContext(ctx)
		memPct, _ := p.MemoryPercentWithContext(ctx)
		name, _ := p.NameWithContext(ctx)
		cmdline, _ := p.CmdlineWithContext(ctx)
		if len(name) > 40 {
			name = name[:40]
		}
		if len(cmdline) > 160 {
			cmdline = cmdline[:160]
		}
		var rss uint64
		if memInfo, memErr := p.MemoryInfoWithContext(ctx); memErr == nil && memInfo != nil {
			rss = memInfo.RSS
		}
		out = append(out, ProcessInfo{
			PID:         p.Pid,
			Name:        name,
			CPUPercent:  cpu,
			MemoryPerc:  memPct,
			RSSBytes:    rss,
			CommandLine: cmdline,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUPercent == out[j].CPUPercent {
			return out[i].RSSBytes > out[j].RSSBytes
		}
		return out[i].CPUPercent > out[j].CPUPercent
	})
	if len(out) > top {
		out = out[:top]
	}
	return out, nil
}

func trimServiceDescription(value string) string {
	return strings.TrimSpace(value)
}
