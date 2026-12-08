// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"sync"
	"time"

	"beholder-core/beholder/internal/config"
)

type Options struct {
	DockerSocket    string
	Thresholds      config.ThresholdsConfig
	DockerInterval  time.Duration
	GPUInterval     time.Duration
	ProcessInterval time.Duration
	ServiceInterval time.Duration
	SMARTInterval   time.Duration
	TopProcesses    int
	CollectServices bool
}

type netSample struct {
	rx uint64
	tx uint64
}

// Collector gathers one snapshot of every configured metric. Slow sources are
// cached between ticks so a 2s collection interval does not run nvidia-smi and
// docker stats every time.
type Collector struct {
	opts Options

	docker *dockerCollector

	mu        sync.Mutex
	cpuPrimed bool
	cpuModel  string
	prevNet   map[string]netSample
	prevNetAt time.Time

	gpuAt     time.Time
	gpus      []GPUInfo
	gpuStatus string

	dockerAt     time.Time
	dockerInfo   DockerInfo
	dockerStatus string

	procAt     time.Time
	processes  []ProcessInfo
	procStatus string

	svcAt     time.Time
	services  []ServiceInfo
	svcStatus string

	sensorsAt    time.Time
	fans         []FanInfo
	power        []PowerInfo
	sensorStatus string

	raidAt     time.Time
	raid       []RAIDInfo
	raidStatus string

	zfsAt     time.Time
	zfs       []ZFSInfo
	zfsStatus string

	smartAt     time.Time
	smart       []SMARTInfo
	smartStatus string
}

func NewCollector(opts Options) *Collector {
	if opts.DockerInterval <= 0 {
		opts.DockerInterval = 5 * time.Second
	}
	if opts.GPUInterval <= 0 {
		opts.GPUInterval = 5 * time.Second
	}
	if opts.ProcessInterval <= 0 {
		opts.ProcessInterval = 10 * time.Second
	}
	if opts.ServiceInterval <= 0 {
		opts.ServiceInterval = 30 * time.Second
	}
	if opts.SMARTInterval <= 0 {
		opts.SMARTInterval = 5 * time.Minute
	}
	return &Collector{
		opts:    opts,
		docker:  newDockerCollector(opts.DockerSocket),
		prevNet: make(map[string]netSample),
	}
}

// Collect returns a full snapshot. Each source reports its own status so the
// app can distinguish "zero" from "collector failed".
func (c *Collector) Collect(ctx context.Context, server ServerInfo) Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	s := Snapshot{
		Schema:    SchemaVersion,
		Timestamp: now.UTC(),
		Server:    server,
	}

	var err error
	s.Host, err = collectHost()
	s.CollectorStatus.Host = statusFromErr(err)

	s.CPU, err = c.collectCPU()
	s.CollectorStatus.CPU = statusFromErr(err)

	s.Memory, err = collectMemory()
	s.CollectorStatus.Memory = statusFromErr(err)

	s.Disks, err = collectDisks()
	s.CollectorStatus.Disk = statusFromErr(err)

	s.DiskIO, err = collectDiskIO()
	s.CollectorStatus.DiskIO = statusFromErr(err)

	s.Network, err = c.collectNetwork(now)
	s.CollectorStatus.Network = statusFromErr(err)

	if c.gpuAt.IsZero() || now.Sub(c.gpuAt) >= c.opts.GPUInterval {
		c.gpus, err = collectGPUs(ctx)
		c.gpuAt = now
		c.gpuStatus = statusFromErr(err)
	}
	s.GPUs = append([]GPUInfo(nil), c.gpus...)
	s.CollectorStatus.GPU = c.gpuStatus

	if c.dockerAt.IsZero() || now.Sub(c.dockerAt) >= c.opts.DockerInterval {
		c.dockerInfo = c.docker.collect(ctx)
		c.dockerAt = now
		if c.dockerInfo.Available {
			c.dockerStatus = CollectorOK
		} else {
			c.dockerStatus = CollectorUnavailable + ": " + c.dockerInfo.Error
		}
	}
	s.Docker = c.dockerInfo
	s.CollectorStatus.Docker = c.dockerStatus

	if c.opts.TopProcesses > 0 {
		if c.procAt.IsZero() || now.Sub(c.procAt) >= c.opts.ProcessInterval {
			c.processes, err = collectProcesses(ctx, c.opts.TopProcesses)
			c.procAt = now
			c.procStatus = statusFromErr(err)
		}
		s.Processes = append([]ProcessInfo(nil), c.processes...)
		s.CollectorStatus.Processes = c.procStatus
	} else {
		s.CollectorStatus.Processes = CollectorDisabled
	}

	if c.opts.CollectServices {
		if c.svcAt.IsZero() || now.Sub(c.svcAt) >= c.opts.ServiceInterval {
			c.services, err = collectServices(ctx)
			c.svcAt = now
			c.svcStatus = statusFromErr(err)
		}
		s.Services = append([]ServiceInfo(nil), c.services...)
		s.CollectorStatus.Services = c.svcStatus
	} else {
		s.CollectorStatus.Services = CollectorDisabled
	}

	if c.sensorsAt.IsZero() || now.Sub(c.sensorsAt) >= 10*time.Second {
		c.fans, c.power, err = collectSensors()
		c.sensorsAt = now
		c.sensorStatus = statusFromErr(err)
	}
	s.Fans = append([]FanInfo(nil), c.fans...)
	s.Power = append([]PowerInfo(nil), c.power...)
	s.CollectorStatus.Sensors = c.sensorStatus

	if c.raidAt.IsZero() || now.Sub(c.raidAt) >= time.Minute {
		c.raid, c.raidStatus = collectRAID()
		c.raidAt = now
	}
	s.RAID = append([]RAIDInfo(nil), c.raid...)
	s.CollectorStatus.RAID = c.raidStatus

	if c.zfsAt.IsZero() || now.Sub(c.zfsAt) >= time.Minute {
		c.zfs, c.zfsStatus = collectZFS(ctx)
		c.zfsAt = now
	}
	s.ZFS = append([]ZFSInfo(nil), c.zfs...)
	s.CollectorStatus.ZFS = c.zfsStatus

	if c.smartAt.IsZero() || now.Sub(c.smartAt) >= c.opts.SMARTInterval {
		c.smart, c.smartStatus = collectSMART(ctx)
		c.smartAt = now
	}
	s.SMART = append([]SMARTInfo(nil), c.smart...)
	s.CollectorStatus.SMART = c.smartStatus

	assess(&s, c.opts.Thresholds)
	return s
}

func statusFromErr(err error) string {
	if err == nil {
		return CollectorOK
	}
	return "error: " + err.Error()
}
