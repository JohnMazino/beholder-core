// SPDX-License-Identifier: MIT

package metrics

import (
	"sort"
	"time"

	psnet "github.com/shirou/gopsutil/net"
)

func (c *Collector) collectNetwork(now time.Time) ([]NetworkInfo, error) {
	counters, err := psnet.IOCounters(true)
	if err != nil {
		return nil, err
	}

	interfaces, _ := psnet.Interfaces()
	ifaceState := make(map[string]psnet.InterfaceStat, len(interfaces))
	for _, iface := range interfaces {
		ifaceState[iface.Name] = iface
	}

	elapsed := 0.0
	if !c.prevNetAt.IsZero() {
		elapsed = now.Sub(c.prevNetAt).Seconds()
	}

	out := make([]NetworkInfo, 0, len(counters))
	for _, ct := range counters {
		if ct.Name == "lo" {
			continue
		}
		info := NetworkInfo{
			Iface:        ct.Name,
			RxTotalBytes: ct.BytesRecv,
			TxTotalBytes: ct.BytesSent,
			Errin:        ct.Errin,
			Errout:       ct.Errout,
			Dropin:       ct.Dropin,
			Dropout:      ct.Dropout,
		}
		if iface, ok := ifaceState[ct.Name]; ok {
			info.Up = hasFlag(iface.Flags, "up")
			info.MTU = iface.MTU
			info.MAC = iface.HardwareAddr
		}
		if prev, ok := c.prevNet[ct.Name]; ok && elapsed > 0 {
			if ct.BytesRecv >= prev.rx {
				info.RxBytesPerSec = uint64(float64(ct.BytesRecv-prev.rx) / elapsed)
			}
			if ct.BytesSent >= prev.tx {
				info.TxBytesPerSec = uint64(float64(ct.BytesSent-prev.tx) / elapsed)
			}
		}
		c.prevNet[ct.Name] = netSample{rx: ct.BytesRecv, tx: ct.BytesSent}
		out = append(out, info)
	}

	c.prevNetAt = now
	sort.Slice(out, func(i, j int) bool { return out[i].Iface < out[j].Iface })
	return out, nil
}

func hasFlag(flags []string, want string) bool {
	for _, flag := range flags {
		if flag == want {
			return true
		}
	}
	return false
}
