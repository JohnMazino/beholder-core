// SPDX-License-Identifier: MIT

package metrics

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type dockerContainer struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
}

type dockerCPUUsage struct {
	TotalUsage  uint64   `json:"total_usage"`
	PercpuUsage []uint64 `json:"percpu_usage"`
}

type dockerCPUStats struct {
	CPUUsage       dockerCPUUsage `json:"cpu_usage"`
	SystemCPUUsage uint64         `json:"system_cpu_usage"`
	OnlineCPUs     uint32         `json:"online_cpus"`
}

type dockerMemoryStats struct {
	Usage uint64            `json:"usage"`
	Limit uint64            `json:"limit"`
	Stats map[string]uint64 `json:"stats"`
}

type dockerNetStats struct {
	RxBytes uint64 `json:"rx_bytes"`
	TxBytes uint64 `json:"tx_bytes"`
}

type dockerStats struct {
	CPUStats    dockerCPUStats            `json:"cpu_stats"`
	PreCPUStats dockerCPUStats            `json:"precpu_stats"`
	MemoryStats dockerMemoryStats         `json:"memory_stats"`
	Networks    map[string]dockerNetStats `json:"networks"`
	PidsStats   struct {
		Current uint64 `json:"current"`
	} `json:"pids_stats"`
	BlkioStats struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

type dockerInspect struct {
	RestartCount int `json:"RestartCount"`
	State        struct {
		Status    string `json:"Status"`
		StartedAt string `json:"StartedAt"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

type dockerVersion struct {
	APIVersion string `json:"ApiVersion"`
}

type dockerPrev struct {
	total  uint64
	system uint64
}

type dockerCollector struct {
	socket string
	client *http.Client

	mu   sync.Mutex
	prev map[string]dockerPrev

	apiMu      sync.Mutex
	apiPrefix  string
	apiChecked time.Time
}

func newDockerCollector(socket string) *dockerCollector {
	d := &dockerCollector{socket: socket, prev: make(map[string]dockerPrev)}
	if socket == "" {
		return d
	}
	d.client = &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", socket)
			},
			DisableCompression: true,
		},
	}
	return d
}

type parsedContainerStats struct {
	cpu        float64
	memUsed    uint64
	memLimit   uint64
	memPercent float64
	rx         uint64
	tx         uint64
	pids       uint64
	blockRead  uint64
	blockWrite uint64
}

func (d *dockerCollector) collect(ctx context.Context) DockerInfo {
	if d.client == nil {
		return DockerInfo{Error: "docker socket not configured", Containers: []ContainerInfo{}}
	}

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	d.ensureAPIVersion(ctx)

	var list []dockerContainer
	if err := d.getJSON(ctx, "/containers/json?all=true", &list); err != nil {
		return DockerInfo{Error: err.Error(), Containers: []ContainerInfo{}}
	}

	infos := make([]ContainerInfo, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	alive := make(map[string]bool, len(list))

	for i, c := range list {
		name := c.ID
		if len(name) > 12 {
			name = name[:12]
		}
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		infos[i] = ContainerInfo{
			ID:     c.ID,
			Name:   name,
			Image:  c.Image,
			State:  c.State,
			Status: c.Status,
		}
		alive[c.ID] = true
		if c.State != "running" {
			continue
		}

		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			if stats, err := d.containerStats(ctx, id); err == nil {
				infos[index].CPUPercent = stats.cpu
				infos[index].MemUsed = stats.memUsed
				infos[index].MemLimit = stats.memLimit
				infos[index].MemPercent = stats.memPercent
				infos[index].NetRxBytes = stats.rx
				infos[index].NetTxBytes = stats.tx
				infos[index].PIDs = stats.pids
				infos[index].BlockRead = stats.blockRead
				infos[index].BlockWrite = stats.blockWrite
			}
			if inspect, err := d.containerInspect(ctx, id); err == nil {
				infos[index].RestartCount = inspect.RestartCount
				infos[index].StartedAt = inspect.State.StartedAt
				if inspect.State.Health != nil {
					infos[index].Health = inspect.State.Health.Status
				}
				if started, err := time.Parse(time.RFC3339Nano, inspect.State.StartedAt); err == nil && !started.IsZero() {
					infos[index].UptimeSec = uint64(time.Since(started).Seconds())
				}
			}
		}(i, c.ID)
	}
	wg.Wait()

	d.mu.Lock()
	for id := range d.prev {
		if !alive[id] {
			delete(d.prev, id)
		}
	}
	d.mu.Unlock()

	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return DockerInfo{Available: true, Containers: infos}
}

func (d *dockerCollector) containerStats(ctx context.Context, id string) (parsedContainerStats, error) {
	var stats dockerStats
	if err := d.getJSON(ctx, "/containers/"+id+"/stats?stream=false", &stats); err != nil {
		return parsedContainerStats{}, err
	}

	online := stats.CPUStats.OnlineCPUs
	if online == 0 {
		online = uint32(len(stats.CPUStats.CPUUsage.PercpuUsage))
	}
	if online == 0 {
		online = 1
	}

	d.mu.Lock()
	prev, hadPrev := d.prev[id]
	d.prev[id] = dockerPrev{
		total:  stats.CPUStats.CPUUsage.TotalUsage,
		system: stats.CPUStats.SystemCPUUsage,
	}
	d.mu.Unlock()

	var cpuDelta, systemDelta uint64
	if hadPrev &&
		stats.CPUStats.SystemCPUUsage >= prev.system &&
		stats.CPUStats.CPUUsage.TotalUsage >= prev.total {
		cpuDelta = stats.CPUStats.CPUUsage.TotalUsage - prev.total
		systemDelta = stats.CPUStats.SystemCPUUsage - prev.system
	} else if stats.PreCPUStats.SystemCPUUsage > 0 &&
		stats.CPUStats.SystemCPUUsage >= stats.PreCPUStats.SystemCPUUsage {
		if stats.CPUStats.CPUUsage.TotalUsage >= stats.PreCPUStats.CPUUsage.TotalUsage {
			cpuDelta = stats.CPUStats.CPUUsage.TotalUsage - stats.PreCPUStats.CPUUsage.TotalUsage
		}
		systemDelta = stats.CPUStats.SystemCPUUsage - stats.PreCPUStats.SystemCPUUsage
	}

	result := parsedContainerStats{}
	if systemDelta > 0 && cpuDelta > 0 {
		result.cpu = float64(cpuDelta) / float64(systemDelta) * float64(online) * 100
	}

	used := stats.MemoryStats.Usage
	if cache, ok := stats.MemoryStats.Stats["cache"]; ok && cache <= used {
		used -= cache
	} else if inactive, ok := stats.MemoryStats.Stats["inactive_file"]; ok && inactive <= used {
		used -= inactive
	}
	result.memUsed = used
	result.memLimit = stats.MemoryStats.Limit
	if result.memLimit > 0 && result.memLimit < 1<<61 {
		result.memPercent = float64(used) / float64(result.memLimit) * 100
	}

	for _, network := range stats.Networks {
		result.rx += network.RxBytes
		result.tx += network.TxBytes
	}
	result.pids = stats.PidsStats.Current
	for _, entry := range stats.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read":
			result.blockRead += entry.Value
		case "write":
			result.blockWrite += entry.Value
		}
	}
	return result, nil
}

func (d *dockerCollector) containerInspect(ctx context.Context, id string) (dockerInspect, error) {
	var inspect dockerInspect
	err := d.getJSON(ctx, "/containers/"+id+"/json", &inspect)
	return inspect, err
}

func (d *dockerCollector) ensureAPIVersion(ctx context.Context) {
	d.apiMu.Lock()
	if !d.apiChecked.IsZero() && time.Since(d.apiChecked) < time.Hour {
		d.apiMu.Unlock()
		return
	}
	d.apiChecked = time.Now()
	d.apiMu.Unlock()

	var version dockerVersion
	if err := d.getJSON(ctx, "/version", &version); err == nil && version.APIVersion != "" {
		d.apiMu.Lock()
		d.apiPrefix = "/v" + version.APIVersion
		d.apiMu.Unlock()
	}
}

func (d *dockerCollector) requestPath(path string) string {
	d.apiMu.Lock()
	prefix := d.apiPrefix
	d.apiMu.Unlock()
	return prefix + path
}

// DockerLogs returns the tail of a container's stdout/stderr. Docker multiplexes
// non-TTY streams with 8-byte headers; TTY streams are returned as plain text.
func DockerLogs(ctx context.Context, socket, id string, tail int) (string, error) {
	if tail <= 0 {
		tail = 100
	}
	if tail > 1000 {
		tail = 1000
	}
	d := newDockerCollector(socket)
	if d.client == nil {
		return "", fmt.Errorf("docker socket not configured")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d.ensureAPIVersion(ctx)

	path := "/containers/" + url.PathEscape(id) + "/logs?stdout=1&stderr=1&tail=" + strconv.Itoa(tail) + "&timestamps=0"
	body, status, err := d.getRaw(ctx, path)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("docker logs: status %d", status)
	}
	return decodeDockerLogs(body), nil
}

func decodeDockerLogs(body []byte) string {
	var out bytes.Buffer
	for len(body) >= 8 {
		stream := body[0]
		size := int(binary.BigEndian.Uint32(body[4:8]))
		if stream > 2 || size == 0 || size > len(body)-8 {
			out.Write(body)
			return out.String()
		}
		out.Write(body[8 : 8+size])
		body = body[8+size:]
	}
	if len(body) > 0 {
		out.Write(body)
	}
	return out.String()
}

func (d *dockerCollector) getRaw(ctx context.Context, path string) ([]byte, int, error) {
	requestPath := d.requestPath(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+requestPath, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func (d *dockerCollector) getJSON(ctx context.Context, path string, target any) error {
	requestPath := d.requestPath(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+requestPath, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("docker %s: %s: %s", requestPath, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(target)
}
