// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func collectServices(ctx context.Context) ([]ServiceInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "systemctl",
		"list-units", "--type=service", "--state=failed",
		"--no-legend", "--plain", "--no-pager")
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var services []ServiceInfo
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		description := ""
		if len(fields) > 4 {
			description = trimServiceDescription(strings.Join(fields[4:], " "))
		}
		services = append(services, ServiceInfo{
			Name:        fields[0],
			Load:        fields[1],
			Active:      fields[2],
			Sub:         fields[3],
			Description: description,
		})
	}
	return services, nil
}
