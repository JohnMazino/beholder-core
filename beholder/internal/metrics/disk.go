// SPDX-License-Identifier: MIT

package metrics

import (
	"sort"
	"strings"

	"github.com/shirou/gopsutil/disk"
)

var skippedFSTypes = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "squashfs": true, "overlay": true,
	"proc": true, "sysfs": true, "cgroup": true, "cgroup2": true,
	"devpts": true, "mqueue": true, "hugetlbfs": true, "debugfs": true,
	"tracefs": true, "securityfs": true, "pstore": true, "bpf": true,
	"autofs": true, "fusectl": true, "configfs": true, "ramfs": true,
	"binfmt_misc": true, "nsfs": true,
	// Network filesystems can block statfs for a long time when the server is
	// unreachable; skip them so a single dead NFS mount cannot stall a tick.
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"fuse.sshfs": true, "9p": true, "glusterfs": true, "ceph": true,
	"lustre": true, "afs": true, "davfs": true,
}

var skippedMountPrefixes = []string{
	"/snap", "/run", "/sys", "/proc", "/dev", "/var/lib/docker",
	"/var/lib/kubelet", "/var/lib/containers",
}

func collectDisks() ([]DiskInfo, error) {
	parts, err := disk.Partitions(false)
	if err != nil {
		return nil, err
	}

	// A device can be mounted many times (btrfs subvolumes, bind mounts). Report
	// each filesystem once, using its shortest mount path, otherwise a nearly
	// full btrfs disk produces a dozen identical alerts.
	best := make(map[string]DiskInfo)
	seenMount := make(map[string]bool)

	for _, p := range parts {
		if skippedFSTypes[strings.ToLower(p.Fstype)] {
			continue
		}
		if strings.HasPrefix(p.Device, "/dev/loop") || seenMount[p.Mountpoint] {
			continue
		}
		if isSkippedMount(p.Mountpoint) {
			continue
		}

		usage, err := disk.Usage(p.Mountpoint)
		if err != nil {
			continue
		}
		seenMount[p.Mountpoint] = true

		key := p.Device
		if key == "" {
			key = p.Mountpoint
		}
		info := DiskInfo{
			Device:            p.Device,
			Mount:             p.Mountpoint,
			FSType:            p.Fstype,
			Total:             usage.Total,
			Used:              usage.Used,
			Free:              usage.Free,
			UsedPercent:       usage.UsedPercent,
			InodesTotal:       usage.InodesTotal,
			InodesUsed:        usage.InodesUsed,
			InodesUsedPercent: usage.InodesUsedPercent,
		}
		if current, ok := best[key]; !ok || mountDepth(info.Mount) < mountDepth(current.Mount) {
			best[key] = info
		}
	}

	out := make([]DiskInfo, 0, len(best))
	for _, d := range best {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out, nil
}

func isSkippedMount(mount string) bool {
	for _, prefix := range skippedMountPrefixes {
		if mount == prefix || strings.HasPrefix(mount, prefix+"/") {
			return true
		}
	}
	return false
}

func mountDepth(mount string) int {
	return strings.Count(mount, "/")
}
